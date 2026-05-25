package predictor

import (
	"context"
	"errors"
	"math/rand/v2"
	"runtime"
	"sync"

	"golang.org/x/sync/errgroup"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// sampler is an optional capability a stochastic MatchPredictor can
// expose. When it does, Monte Carlo drives each simulation through its
// own RNG instead of the predictor's shared one. That makes a run
// reproducible from the base seed and lets the goroutines sample
// without fighting over a single lock.
type sampler interface {
	sampleMatch(rng *rand.Rand, home, away domain.Team) (domain.MatchResult, error)
}

// MonteCarlo simulates the remaining fixtures many times and counts how
// often each team ends up top. The inner predictor must be stochastic,
// otherwise every run crowns the same winner. Simulations fan out over
// runtime.NumCPU() goroutines.
type MonteCarlo struct {
	Predictor   domain.MatchPredictor
	Scorer      domain.Scorer
	Sorter      domain.TableSorter
	Simulations int
	Parallelism int
	seed        uint64
}

// NewMonteCarlo builds a MonteCarlo predictor. simulations must be
// positive. seed fixes the random stream so results are reproducible;
// pass time.Now().UnixNano() in production and a constant in tests.
func NewMonteCarlo(p domain.MatchPredictor, s domain.Scorer, ts domain.TableSorter, simulations int, seed uint64) *MonteCarlo {
	return &MonteCarlo{
		Predictor:   p,
		Scorer:      s,
		Sorter:      ts,
		Simulations: simulations,
		Parallelism: runtime.NumCPU(),
		seed:        seed,
	}
}

// PredictChampionship runs the simulations in parallel and reports each
// team's share of titles.
func (m *MonteCarlo) PredictChampionship(ctx context.Context, state domain.SeasonState) (domain.ChampionshipForecast, error) {
	if m.Simulations <= 0 {
		return nil, errors.New("montecarlo: simulations must be > 0")
	}

	teamByID := make(map[int64]domain.Team, len(state.Teams))
	for _, t := range state.Teams {
		teamByID[t.ID] = t
	}

	var (
		mu        sync.Mutex
		winCounts = make(map[int64]int64, len(state.Teams))
	)

	g, gctx := errgroup.WithContext(ctx)
	if m.Parallelism > 0 {
		g.SetLimit(m.Parallelism)
	}

	for i := 0; i < m.Simulations; i++ {
		g.Go(func() error {
			// Each simulation owns its RNG, seeded from the base seed and
			// its index, so the result is deterministic no matter how the
			// goroutines interleave.
			rng := rand.New(rand.NewPCG(m.seed, uint64(i)))
			played := append([]domain.Match(nil), state.Played...)
			for _, f := range state.Remaining {
				if err := gctx.Err(); err != nil {
					return err
				}
				res, err := m.predict(gctx, rng, teamByID[f.HomeID], teamByID[f.AwayID])
				if err != nil {
					return err
				}
				played = append(played, domain.Match{Fixture: f, Played: true, Score: res.Score})
			}
			standings := domain.ComputeStandings(played, state.Teams, m.Scorer, m.Sorter)
			if len(standings) == 0 {
				return nil
			}
			mu.Lock()
			winCounts[standings[0].Team.ID]++
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	inv := 1.0 / float64(m.Simulations)
	out := make(domain.ChampionshipForecast, 0, len(state.Teams))
	for _, t := range state.Teams {
		out = append(out, domain.ForecastEntry{
			TeamID:      t.ID,
			Probability: domain.Probability(float64(winCounts[t.ID]) * inv),
		})
	}
	sortForecastDesc(out)
	return out, nil
}

// predict samples one match. It uses the per-simulation RNG when the
// predictor supports it and otherwise falls back to PredictMatch, which
// is fine for deterministic predictors that ignore randomness anyway.
func (m *MonteCarlo) predict(ctx context.Context, rng *rand.Rand, home, away domain.Team) (domain.MatchResult, error) {
	if s, ok := m.Predictor.(sampler); ok {
		return s.sampleMatch(rng, home, away)
	}
	return m.Predictor.PredictMatch(ctx, home, away)
}

var _ domain.ChampionshipPredictor = (*MonteCarlo)(nil)
