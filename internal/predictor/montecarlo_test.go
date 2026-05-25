package predictor

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// fixedHomeWin always returns a 1-0 home result.
type fixedHomeWin struct{}

func (fixedHomeWin) PredictMatch(_ context.Context, _, _ domain.Team) (domain.MatchResult, error) {
	return domain.MatchResult{Score: domain.Score{Home: 1, Away: 0}}, nil
}

// boomingPredictor errors after a fixed number of calls (test cancellation).
type boomingPredictor struct {
	max  int
	seen int
}

func (b *boomingPredictor) PredictMatch(_ context.Context, _, _ domain.Team) (domain.MatchResult, error) {
	b.seen++
	if b.seen > b.max {
		return domain.MatchResult{}, errors.New("boom")
	}
	return domain.MatchResult{Score: domain.Score{Home: 1, Away: 0}}, nil
}

func TestMonteCarloSumsToOne(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A", Strength: 80},
		{ID: 2, Name: "B", Strength: 60},
		{ID: 3, Name: "C", Strength: 50},
		{ID: 4, Name: "D", Strength: 40},
	}
	state := buildFreshState(teams)
	mc := NewMonteCarlo(NewWeightedRandom(99, 0.15), testScorer{}, testSorter{}, 1000, 1)
	fc, err := mc.PredictChampionship(context.Background(), state)
	if err != nil {
		t.Fatalf("predict: %v", err)
	}
	if len(fc) != 4 {
		t.Fatalf("len=%d, want 4", len(fc))
	}
	sum := domain.Probability(0)
	for _, e := range fc {
		sum += e.Probability
	}
	if math.Abs(float64(sum)-1.0) > 1e-9 {
		t.Errorf("sum=%v, want 1.0", sum)
	}
	// Forecast must be sorted descending.
	for i := 1; i < len(fc); i++ {
		if fc[i-1].Probability < fc[i].Probability {
			t.Errorf("not sorted desc at %d: %v < %v", i, fc[i-1].Probability, fc[i].Probability)
		}
	}
}

func TestMonteCarloDeterministicInner(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A", Strength: 70},
		{ID: 2, Name: "B", Strength: 50},
	}
	state := buildFreshState(teams)
	// fixedHomeWin always reports 1-0 home wins. For a 2-team home/away
	// double round-robin, both teams win one match → tied → tiebreaker
	// goes to lower TeamID (1).
	mc := NewMonteCarlo(fixedHomeWin{}, testScorer{}, testSorter{}, 200, 1)
	fc, err := mc.PredictChampionship(context.Background(), state)
	if err != nil {
		t.Fatalf("predict: %v", err)
	}
	if fc[0].Probability != 1.0 || fc[0].TeamID != 1 {
		t.Errorf("expected team 1 at 1.0, got %+v", fc[0])
	}
}

func TestMonteCarloErrorsPropagate(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A", Strength: 70},
		{ID: 2, Name: "B", Strength: 50},
	}
	state := buildFreshState(teams)
	mc := NewMonteCarlo(&boomingPredictor{max: 5}, testScorer{}, testSorter{}, 100, 1)
	mc.Parallelism = 1 // boomingPredictor's call counter isn't concurrency safe
	_, err := mc.PredictChampionship(context.Background(), state)
	if err == nil {
		t.Error("expected error from booming predictor")
	}
}

func TestMonteCarloReproducibleUnderParallelism(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A", Strength: 80},
		{ID: 2, Name: "B", Strength: 60},
		{ID: 3, Name: "C", Strength: 50},
		{ID: 4, Name: "D", Strength: 40},
	}
	state := buildFreshState(teams)
	// Same seed must give the same forecast even with goroutines racing,
	// because each simulation owns an RNG seeded from (seed, index).
	run := func() domain.ChampionshipForecast {
		mc := NewMonteCarlo(NewWeightedRandom(7, 0.15), testScorer{}, testSorter{}, 500, 1234)
		fc, err := mc.PredictChampionship(context.Background(), state)
		if err != nil {
			t.Fatalf("predict: %v", err)
		}
		return fc
	}
	a, b := run(), run()
	if len(a) != len(b) {
		t.Fatalf("length mismatch %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Errorf("entry %d differs: %+v vs %+v", i, a[i], b[i])
		}
	}
}

func TestMonteCarloDoesNotMutateInput(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A", Strength: 70},
		{ID: 2, Name: "B", Strength: 50},
	}
	state := buildFreshState(teams)
	playedLen := len(state.Played)
	remainingLen := len(state.Remaining)
	mc := NewMonteCarlo(NewWeightedRandom(5, 0.1), testScorer{}, testSorter{}, 100, 1)
	if _, err := mc.PredictChampionship(context.Background(), state); err != nil {
		t.Fatalf("predict: %v", err)
	}
	if len(state.Played) != playedLen || len(state.Remaining) != remainingLen {
		t.Errorf("input mutated")
	}
}
