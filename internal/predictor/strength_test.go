package predictor

import (
	"context"
	"testing"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func TestStrengthRatioBalanced(t *testing.T) {
	t.Parallel()
	p := NewStrengthRatio(2.5, 1)
	res, err := p.PredictMatch(context.Background(),
		domain.Team{ID: 1, Strength: 80},
		domain.Team{ID: 2, Strength: 80})
	if err != nil {
		t.Fatalf("PredictMatch: %v", err)
	}
	// Equal strength → home 1+1=2, away 1 → 2-1.
	if res.Score != (domain.Score{Home: 2, Away: 1}) {
		t.Errorf("balanced: got %v, want 2-1", res.Score)
	}
}

func TestStrengthRatioFavoursHome(t *testing.T) {
	t.Parallel()
	p := NewStrengthRatio(2.5, 1)
	res, _ := p.PredictMatch(context.Background(),
		domain.Team{ID: 1, Strength: 100},
		domain.Team{ID: 2, Strength: 50})
	// home = round(2.5 * 100/150) + 1 = round(1.67) + 1 = 2 + 1 = 3
	// away = round(2.5 * 50/150)       = round(0.83)     = 1
	if res.Score != (domain.Score{Home: 3, Away: 1}) {
		t.Errorf("home-favoured: got %v, want 3-1", res.Score)
	}
}

func TestStrengthRatioFavoursAway(t *testing.T) {
	t.Parallel()
	p := NewStrengthRatio(2.5, 1)
	res, _ := p.PredictMatch(context.Background(),
		domain.Team{ID: 1, Strength: 50},
		domain.Team{ID: 2, Strength: 100})
	// home = round(2.5 * 50/150) + 1 = 1 + 1 = 2
	// away = round(2.5 * 100/150)    = round(1.67) = 2
	if res.Score != (domain.Score{Home: 2, Away: 2}) {
		t.Errorf("away-favoured: got %v, want 2-2", res.Score)
	}
}

func TestStrengthRatioZeroStrength(t *testing.T) {
	t.Parallel()
	p := NewStrengthRatio(2.5, 1)
	_, err := p.PredictMatch(context.Background(),
		domain.Team{ID: 1, Strength: 0},
		domain.Team{ID: 2, Strength: 0})
	if err == nil {
		t.Fatal("expected error for zero strengths")
	}
}
