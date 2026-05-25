package predictor

import (
	"context"
	"math"
	"math/rand/v2"
	"sort"
	"sync"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// seedRatings are real ClubElo ratings captured on 2026-05-25 from
// http://api.clubelo.com/{team}. They seed the Elo predictor for the
// demo clubs; any team not listed falls back to a strength derived
// value so arbitrary rosters still work.
//
// Source: ClubElo project, http://clubelo.com.
var seedRatings = map[string]float64{
	"Arsenal":         2062.51,
	"Manchester City": 1980.94,
	"Liverpool":       1913.30,
	"Chelsea":         1840.20,
}

// Elo defaults, tuned to plausible football values:
//
//	KFactor       = 20    standard FIFA/ClubElo learning rate
//	DrawShare     = 0.26  fraction of outcomes that end level
//	HomeAdvantage = 65    rating points, the long-run home edge ClubElo
//	                      sees across top European leagues
//	FallbackBase  = 1500  seed for unknown teams, plus Strength * 5
const (
	DefaultEloKFactor       = 20.0
	DefaultEloDrawShare     = 0.26
	DefaultEloFallbackBase  = 1500.0
	DefaultEloStrengthSpan  = 5.0
	DefaultEloHomeAdvantage = 65.0
)

// EloConfig holds the tunables. The zero value is not useful; start
// from DefaultEloConfig.
type EloConfig struct {
	KFactor       float64
	DrawShare     float64
	HomeAdvantage float64
	FallbackBase  float64
	StrengthSpan  float64
}

// DefaultEloConfig returns the production configuration.
func DefaultEloConfig() EloConfig {
	return EloConfig{
		KFactor:       DefaultEloKFactor,
		DrawShare:     DefaultEloDrawShare,
		HomeAdvantage: DefaultEloHomeAdvantage,
		FallbackBase:  DefaultEloFallbackBase,
		StrengthSpan:  DefaultEloStrengthSpan,
	}
}

// seedRating returns a team's starting rating: its ClubElo snapshot if
// we have one, otherwise a strength derived fallback.
func (c EloConfig) seedRating(t domain.Team) float64 {
	if r, ok := seedRatings[t.Name]; ok {
		return r
	}
	return c.FallbackBase + float64(t.Strength)*c.StrengthSpan
}

// computeRatings replays the played matches in chronological order and
// applies the standard Elo update after each:
//
//	expectedHome = 1 / (1 + 10^((ratingAway - ratingHome - homeAdv) / 400))
//	actualHome   = 1 win, 0.5 draw, 0 loss
//	delta        = K * (actualHome - expectedHome)
//	ratingHome  += delta
//	ratingAway  -= delta
//
// Sorting by PlayedAt keeps the updates composing in the order the
// matches actually happened.
func (c EloConfig) computeRatings(teams []domain.Team, played []domain.Match) map[int64]float64 {
	ratings := make(map[int64]float64, len(teams))
	for _, t := range teams {
		ratings[t.ID] = c.seedRating(t)
	}
	ordered := make([]domain.Match, len(played))
	copy(ordered, played)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].PlayedAt.Before(ordered[j].PlayedAt)
	})
	for _, m := range ordered {
		if !m.Played {
			continue
		}
		rh, ra := ratings[m.Fixture.HomeID], ratings[m.Fixture.AwayID]
		expectedHome := expectedScore(rh+c.HomeAdvantage, ra)
		var actualHome float64
		switch {
		case m.Score.Home > m.Score.Away:
			actualHome = 1.0
		case m.Score.Home < m.Score.Away:
			actualHome = 0.0
		default:
			actualHome = 0.5
		}
		delta := c.KFactor * (actualHome - expectedHome)
		ratings[m.Fixture.HomeID] = rh + delta
		ratings[m.Fixture.AwayID] = ra - delta
	}
	return ratings
}

// expectedScore is the Elo win expectancy for the left side against the
// right, using the standard logistic with a 400-point base.
func expectedScore(rA, rB float64) float64 {
	return 1.0 / (1.0 + math.Pow(10, (rB-rA)/400.0))
}

// outcomeProbabilities splits the win expectancy into home/draw/away.
// Draws take a fixed share; the rest splits between win and loss in
// proportion to the expected score.
func (c EloConfig) outcomeProbabilities(homeRating, awayRating float64) (pHome, pDraw, pAway float64) {
	expHome := expectedScore(homeRating+c.HomeAdvantage, awayRating)
	pDraw = c.DrawShare
	winMass := 1.0 - pDraw
	pHome = expHome * winMass
	pAway = winMass - pHome
	return
}

// eloMatchPredictor turns precomputed ratings into sampled scorelines.
// EloMonteCarlo builds one per forecast so the ratings reflect the
// current history.
type eloMatchPredictor struct {
	cfg     EloConfig
	ratings map[int64]float64

	mu  sync.Mutex
	rng *rand.Rand
}

func newEloMatchPredictor(cfg EloConfig, ratings map[int64]float64, seed uint64) *eloMatchPredictor {
	return &eloMatchPredictor{
		cfg:     cfg,
		ratings: ratings,
		rng:     newRNG(seed),
	}
}

// PredictMatch samples an outcome from the Elo probabilities under the
// shared lock.
func (p *eloMatchPredictor) PredictMatch(_ context.Context, home, away domain.Team) (domain.MatchResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sampleMatch(p.rng, home, away)
}

// sampleMatch picks an outcome from the Elo split, then a scoreline to
// fit it, using the supplied RNG. The ratings map is read-only here, so
// Monte Carlo can call this in parallel with per-simulation RNGs.
func (p *eloMatchPredictor) sampleMatch(rng *rand.Rand, home, away domain.Team) (domain.MatchResult, error) {
	pHome, pDraw, _ := p.cfg.outcomeProbabilities(p.ratings[home.ID], p.ratings[away.ID])
	switch r := rng.Float64(); {
	case r < pHome:
		w, l := sampleWinScore(rng)
		return domain.MatchResult{Score: domain.Score{Home: w, Away: l}}, nil
	case r < pHome+pDraw:
		g := sampleDrawScore(rng)
		return domain.MatchResult{Score: domain.Score{Home: g, Away: g}}, nil
	default:
		w, l := sampleWinScore(rng)
		return domain.MatchResult{Score: domain.Score{Home: l, Away: w}}, nil
	}
}

var _ domain.MatchPredictor = (*eloMatchPredictor)(nil)

// EloMonteCarlo derives Elo ratings from the played history, then runs
// the shared MonteCarlo season simulation over the remaining fixtures
// with those ratings. Only the rating derivation and per-match sampling
// are Elo specific; the simulation loop is reused.
type EloMonteCarlo struct {
	cfg         EloConfig
	scorer      domain.Scorer
	sorter      domain.TableSorter
	simulations int
	seed        uint64
}

// NewEloMonteCarlo builds the predictor. seed fixes the random stream
// so a forecast is reproducible.
func NewEloMonteCarlo(cfg EloConfig, scorer domain.Scorer, sorter domain.TableSorter, simulations int, seed uint64) *EloMonteCarlo {
	if simulations <= 0 {
		simulations = 1000
	}
	return &EloMonteCarlo{cfg: cfg, scorer: scorer, sorter: sorter, simulations: simulations, seed: seed}
}

// PredictChampionship implements domain.ChampionshipPredictor.
func (e *EloMonteCarlo) PredictChampionship(ctx context.Context, state domain.SeasonState) (domain.ChampionshipForecast, error) {
	ratings := e.cfg.computeRatings(state.Teams, state.Played)
	matchPred := newEloMatchPredictor(e.cfg, ratings, e.seed)
	mc := NewMonteCarlo(matchPred, e.scorer, e.sorter, e.simulations, e.seed)
	return mc.PredictChampionship(ctx, state)
}

var _ domain.ChampionshipPredictor = (*EloMonteCarlo)(nil)
