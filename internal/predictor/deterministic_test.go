package predictor

import (
	"context"
	"math"
	"testing"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func buildFreshState(teams []domain.Team) domain.SeasonState {
	var fixtures []domain.Fixture
	id := int64(0)
	for i := 0; i < len(teams); i++ {
		for j := 0; j < len(teams); j++ {
			if i == j {
				continue
			}
			id++
			fixtures = append(fixtures, domain.Fixture{
				ID: id, SeasonID: 1, Week: int(id), HomeID: teams[i].ID, AwayID: teams[j].ID,
			})
		}
	}
	return domain.SeasonState{
		SeasonID: 1, Teams: teams, Played: nil, Remaining: fixtures,
		Standings:   domain.ComputeStandings(nil, teams, testScorer{}, testSorter{}),
		CurrentWeek: 1, TotalWeeks: 2 * (len(teams) - 1),
	}
}

func TestDeterministicProjectionFullSeason(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A", Strength: 90},
		{ID: 2, Name: "B", Strength: 70},
		{ID: 3, Name: "C", Strength: 60},
		{ID: 4, Name: "D", Strength: 50},
	}
	dp := NewDeterministicProjection(
		NewStrengthRatio(2.5, 1),
		testScorer{},
		testSorter{},
	)
	state := buildFreshState(teams)
	fc, err := dp.PredictChampionship(context.Background(), state)
	if err != nil {
		t.Fatalf("predict: %v", err)
	}
	if len(fc) != 4 {
		t.Fatalf("entries=%d, want 4", len(fc))
	}
	// Exactly one team at 1.0, others at 0.
	total := domain.Probability(0)
	ones := 0
	for _, e := range fc {
		total += e.Probability
		if e.Probability == 1 {
			ones++
		}
	}
	if ones != 1 {
		t.Errorf("expected exactly one winner, got %d", ones)
	}
	if math.Abs(float64(total)-1.0) > 1e-9 {
		t.Errorf("probabilities sum=%v, want 1.0", total)
	}
	// Strongest team should win in a deterministic projection.
	if fc[0].TeamID != 1 {
		t.Errorf("expected team 1 (strongest) to win, got %d", fc[0].TeamID)
	}
}

func TestDeterministicProjectionDoesNotMutateInput(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A", Strength: 80},
		{ID: 2, Name: "B", Strength: 60},
	}
	state := buildFreshState(teams)
	playedLen := len(state.Played)
	remainingLen := len(state.Remaining)

	dp := NewDeterministicProjection(NewStrengthRatio(2.5, 1), testScorer{}, testSorter{})
	if _, err := dp.PredictChampionship(context.Background(), state); err != nil {
		t.Fatalf("predict: %v", err)
	}
	if len(state.Played) != playedLen || len(state.Remaining) != remainingLen {
		t.Errorf("predictor mutated input state: played=%d remaining=%d (want %d, %d)",
			len(state.Played), len(state.Remaining), playedLen, remainingLen)
	}
}
