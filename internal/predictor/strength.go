// Package predictor provides MatchPredictor and ChampionshipPredictor
// implementations that plug into the league service.
package predictor

import (
	"context"
	"errors"
	"math"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// Default tuning for StrengthRatio. Picked to produce realistic
// PL scoreline distributions on the 1..100 strength range.
const (
	DefaultGoalScale     = 2.5
	DefaultHomeGoalBonus = 1
)

// StrengthRatio is a deterministic MatchPredictor.
//
//	home goals = round(GoalScale * H/(H+A)) + HomeAdvantage
//	away goals = round(GoalScale * A/(H+A))
//
// Safe for concurrent use because it has no mutable state.
// Reproducible by definition.
type StrengthRatio struct {
	GoalScale     float64
	HomeAdvantage int
}

// NewStrengthRatio constructs a StrengthRatio predictor. Reasonable
// defaults are provided by DefaultStrengthRatio.
func NewStrengthRatio(scale float64, homeAdv int) *StrengthRatio {
	return &StrengthRatio{GoalScale: scale, HomeAdvantage: homeAdv}
}

// DefaultStrengthRatio returns a StrengthRatio with the standard league tuning.
func DefaultStrengthRatio() *StrengthRatio {
	return NewStrengthRatio(DefaultGoalScale, DefaultHomeGoalBonus)
}

// PredictMatch returns the projected score line. Errors only when both
// teams have zero strength (the formula would divide by zero).
func (p *StrengthRatio) PredictMatch(_ context.Context, home, away domain.Team) (domain.MatchResult, error) {
	h := float64(home.Strength)
	a := float64(away.Strength)
	if h+a == 0 {
		return domain.MatchResult{}, errors.New("strength: both teams have zero strength")
	}
	hg := int(math.Round(p.GoalScale*h/(h+a))) + p.HomeAdvantage
	ag := int(math.Round(p.GoalScale * a / (h + a)))
	if hg < 0 {
		hg = 0
	}
	if ag < 0 {
		ag = 0
	}
	return domain.MatchResult{Score: domain.Score{Home: hg, Away: ag}}, nil
}

var _ domain.MatchPredictor = (*StrengthRatio)(nil)
