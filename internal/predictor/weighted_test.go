package predictor

import (
	"context"
	"sync"
	"testing"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func TestWeightedRandomReproducible(t *testing.T) {
	t.Parallel()
	p1 := NewWeightedRandom(42, 0.15)
	p2 := NewWeightedRandom(42, 0.15)
	home := domain.Team{ID: 1, Strength: 70}
	away := domain.Team{ID: 2, Strength: 50}
	for i := 0; i < 20; i++ {
		r1, _ := p1.PredictMatch(context.Background(), home, away)
		r2, _ := p2.PredictMatch(context.Background(), home, away)
		if r1 != r2 {
			t.Fatalf("iter %d: %v vs %v (same seed should be reproducible)", i, r1, r2)
		}
	}
}

func TestWeightedRandomDistribution(t *testing.T) {
	t.Parallel()
	p := NewWeightedRandom(12345, 0.15)
	home := domain.Team{ID: 1, Strength: 60}
	away := domain.Team{ID: 2, Strength: 40}
	var wins, draws, losses int
	const N = 10000
	for i := 0; i < N; i++ {
		r, _ := p.PredictMatch(context.Background(), home, away)
		switch {
		case r.Score.Home > r.Score.Away:
			wins++
		case r.Score.Home < r.Score.Away:
			losses++
		default:
			draws++
		}
	}
	// Wide-bounds sanity: home team should win 40-70% of the time given
	// the 60/40 strength split and home advantage.
	pctWins := float64(wins) / float64(N)
	if pctWins < 0.40 || pctWins > 0.75 {
		t.Errorf("home win rate=%v, expected in [0.40, 0.75]", pctWins)
	}
	// Draws should be in the 15-35% band (drawShare=0.25 with sampling).
	pctDraws := float64(draws) / float64(N)
	if pctDraws < 0.15 || pctDraws > 0.35 {
		t.Errorf("draw rate=%v, expected in [0.15, 0.35]", pctDraws)
	}
}

func TestWeightedRandomConcurrentSafe(t *testing.T) {
	t.Parallel()
	p := NewWeightedRandom(7, 0.1)
	home := domain.Team{ID: 1, Strength: 60}
	away := domain.Team{ID: 2, Strength: 40}
	var wg sync.WaitGroup
	wg.Add(50)
	for i := 0; i < 50; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if _, err := p.PredictMatch(context.Background(), home, away); err != nil {
					t.Errorf("predict: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestWeightedRandomZeroStrength(t *testing.T) {
	t.Parallel()
	p := NewWeightedRandom(1, 0)
	_, err := p.PredictMatch(context.Background(), domain.Team{Strength: 0}, domain.Team{Strength: 0})
	if err == nil {
		t.Error("expected error for zero strengths")
	}
}
