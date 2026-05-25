package predictor

import (
	"context"
	"sort"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// DeterministicProjection plays the remaining fixtures once via the
// inner MatchPredictor and gives probability 1.0 to the projected
// winner, 0.0 to everyone else. Good for a quick preview; for real
// probabilities use MonteCarlo with a stochastic inner predictor.
type DeterministicProjection struct {
	Predictor domain.MatchPredictor
	Scorer    domain.Scorer
	Sorter    domain.TableSorter
}

// NewDeterministicProjection constructs a DeterministicProjection.
func NewDeterministicProjection(p domain.MatchPredictor, s domain.Scorer, ts domain.TableSorter) *DeterministicProjection {
	return &DeterministicProjection{Predictor: p, Scorer: s, Sorter: ts}
}

// PredictChampionship plays every remaining fixture and returns a
// forecast with one winner. Treats the input state as read only.
func (d *DeterministicProjection) PredictChampionship(ctx context.Context, state domain.SeasonState) (domain.ChampionshipForecast, error) {
	// Clone played so we never mutate the caller's slice.
	played := append([]domain.Match(nil), state.Played...)
	teamByID := make(map[int64]domain.Team, len(state.Teams))
	for _, t := range state.Teams {
		teamByID[t.ID] = t
	}
	for _, f := range state.Remaining {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		res, err := d.Predictor.PredictMatch(ctx, teamByID[f.HomeID], teamByID[f.AwayID])
		if err != nil {
			return nil, err
		}
		played = append(played, domain.Match{Fixture: f, Played: true, Score: res.Score})
	}

	standings := domain.ComputeStandings(played, state.Teams, d.Scorer, d.Sorter)
	var winnerID int64
	if len(standings) > 0 {
		winnerID = standings[0].Team.ID
	}

	out := make(domain.ChampionshipForecast, 0, len(state.Teams))
	for _, t := range state.Teams {
		p := domain.Probability(0)
		if t.ID == winnerID {
			p = 1
		}
		out = append(out, domain.ForecastEntry{TeamID: t.ID, Probability: p})
	}
	sortForecastDesc(out)
	return out, nil
}

var _ domain.ChampionshipPredictor = (*DeterministicProjection)(nil)

// sortForecastDesc sorts a forecast in place by probability descending,
// ties broken by TeamID ascending.
func sortForecastDesc(fc domain.ChampionshipForecast) {
	sort.SliceStable(fc, func(i, j int) bool {
		if fc[i].Probability != fc[j].Probability {
			return fc[i].Probability > fc[j].Probability
		}
		return fc[i].TeamID < fc[j].TeamID
	})
}
