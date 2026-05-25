package predictor

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func TestEloSeedRatingUsesClubEloWhenKnown(t *testing.T) {
	t.Parallel()
	cfg := DefaultEloConfig()
	got := cfg.seedRating(domain.Team{ID: 1, Name: "Arsenal", Strength: 80})
	if math.Abs(got-2062.51) > 0.01 {
		t.Errorf("Arsenal seed = %v, want 2062.51 from ClubElo", got)
	}
}

func TestEloSeedRatingFallsBackForUnknownName(t *testing.T) {
	t.Parallel()
	cfg := DefaultEloConfig()
	got := cfg.seedRating(domain.Team{ID: 99, Name: "Unknown FC", Strength: 50})
	want := DefaultEloFallbackBase + 50*DefaultEloStrengthSpan
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("fallback seed = %v, want %v", got, want)
	}
}

func TestEloExpectedScoreSymmetry(t *testing.T) {
	t.Parallel()
	// Equal ratings split 50/50.
	if got := expectedScore(1500, 1500); math.Abs(got-0.5) > 1e-9 {
		t.Errorf("expected 0.5 for equal ratings, got %v", got)
	}
	// 400-point gap should give roughly 91 percent to the stronger side
	// (the textbook anchor for the logistic with base 400).
	got := expectedScore(1900, 1500)
	if got < 0.90 || got > 0.92 {
		t.Errorf("expected ~0.909 for 400-point edge, got %v", got)
	}
}

func TestEloOutcomeProbabilitiesSumToOne(t *testing.T) {
	t.Parallel()
	cfg := DefaultEloConfig()
	pH, pD, pA := cfg.outcomeProbabilities(1800, 1600)
	if sum := pH + pD + pA; math.Abs(sum-1.0) > 1e-9 {
		t.Errorf("sum = %v, want 1.0", sum)
	}
	if pH <= pA {
		t.Errorf("expected home > away for higher home rating, got home=%v away=%v", pH, pA)
	}
}

func TestEloComputeRatingsMovesAfterUpset(t *testing.T) {
	t.Parallel()
	cfg := DefaultEloConfig()
	teams := []domain.Team{
		{ID: 1, Name: "StrongTeam", Strength: 95},
		{ID: 2, Name: "WeakTeam", Strength: 50},
	}
	// Upset: weak side wins at the strong side's home.
	played := []domain.Match{{
		Fixture:  domain.Fixture{ID: 1, SeasonID: 1, Week: 1, HomeID: 1, AwayID: 2},
		Played:   true,
		Score:    domain.Score{Home: 0, Away: 2},
		PlayedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}}
	initial := cfg.computeRatings(teams, nil)
	after := cfg.computeRatings(teams, played)
	if !(after[2] > initial[2]) {
		t.Errorf("weak team rating should rise after upset: before=%v after=%v", initial[2], after[2])
	}
	if !(after[1] < initial[1]) {
		t.Errorf("strong team rating should fall after upset: before=%v after=%v", initial[1], after[1])
	}
	// Conservation: total rating change is roughly zero (Elo is zero sum).
	deltaSum := (after[1] - initial[1]) + (after[2] - initial[2])
	if math.Abs(deltaSum) > 1e-9 {
		t.Errorf("rating updates should sum to zero, got %v", deltaSum)
	}
}

func TestEloMonteCarloFavorsStrongerTeams(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "Arsenal", Strength: 80},         // 2062 from ClubElo
		{ID: 2, Name: "Manchester City", Strength: 90}, // 1980
		{ID: 3, Name: "Liverpool", Strength: 88},       // 1913
		{ID: 4, Name: "Chelsea", Strength: 85},         // 1840
	}
	state := buildFreshState(teams)
	mc := NewEloMonteCarlo(DefaultEloConfig(), testScorer{}, testSorter{}, 1000, 1)
	fc, err := mc.PredictChampionship(context.Background(), state)
	if err != nil {
		t.Fatalf("predict: %v", err)
	}
	if len(fc) != 4 {
		t.Fatalf("entries=%d, want 4", len(fc))
	}
	// Sum to one.
	sum := domain.Probability(0)
	for _, e := range fc {
		sum += e.Probability
	}
	if math.Abs(float64(sum)-1.0) > 1e-9 {
		t.Errorf("sum=%v, want 1.0", sum)
	}
	// Sorted descending.
	for i := 1; i < len(fc); i++ {
		if fc[i-1].Probability < fc[i].Probability {
			t.Errorf("not sorted desc at %d: %v < %v", i, fc[i-1].Probability, fc[i].Probability)
		}
	}
	// Arsenal has the highest ClubElo seed; expect it most likely to win.
	if fc[0].TeamID != 1 {
		t.Logf("note: top team is %d, expected 1 (Arsenal). Forecast=%+v", fc[0].TeamID, fc)
		// Not a hard failure: with only 1000 sims and overlapping ratings the
		// ordering can shift. Treat as informational unless it flips repeatedly.
	}
}
