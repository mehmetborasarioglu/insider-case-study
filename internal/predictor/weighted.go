package predictor

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// DefaultHomeAdvantage is the win-share tilt WeightedRandom gives the
// home side, in line with the long-run home edge in real PL data.
const DefaultHomeAdvantage = 0.15

// WeightedRandom samples an outcome (win, draw, loss) from a strength
// weighted distribution tilted by home advantage, then draws a
// scoreline to match.
//
// Safe for concurrent use: PredictMatch locks the RNG. Each call is a
// handful of RNG draws, so the lock is rarely a bottleneck.
type WeightedRandom struct {
	mu            sync.Mutex
	rng           *rand.Rand
	HomeAdvantage float64 // 0 means no edge; DefaultHomeAdvantage is the usual tilt
}

// NewWeightedRandom builds a WeightedRandom with the given seed. Use
// time.Now().UnixNano() for "random" or a fixed value in tests.
func NewWeightedRandom(seed uint64, homeAdvantage float64) *WeightedRandom {
	return &WeightedRandom{
		rng:           newRNG(seed),
		HomeAdvantage: homeAdvantage,
	}
}

// DefaultWeighted builds a WeightedRandom with the standard home advantage.
func DefaultWeighted(seed uint64) *WeightedRandom {
	return NewWeightedRandom(seed, DefaultHomeAdvantage)
}

// PredictMatch picks an outcome and scoreline using the shared RNG.
func (p *WeightedRandom) PredictMatch(_ context.Context, home, away domain.Team) (domain.MatchResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sampleMatch(p.rng, home, away)
}

// sampleMatch does the work against a caller-supplied RNG. Monte Carlo
// passes a per-simulation RNG so it can run lock-free; it holds no
// shared mutable state of its own.
func (p *WeightedRandom) sampleMatch(rng *rand.Rand, home, away domain.Team) (domain.MatchResult, error) {
	h := float64(home.Strength)
	a := float64(away.Strength)
	if h+a == 0 {
		return domain.MatchResult{}, errors.New("weighted: zero strengths")
	}

	// Home advantage tilts the win share; draws take a fixed slice and
	// the rest is the away win.
	pHome := h * (1 + p.HomeAdvantage) / (h*(1+p.HomeAdvantage) + a)
	const drawShare = 0.25
	pWin := pHome * (1 - drawShare)

	switch r := rng.Float64(); {
	case r < pWin:
		w, l := sampleWinScore(rng)
		return domain.MatchResult{Score: domain.Score{Home: w, Away: l}}, nil
	case r < pWin+drawShare:
		g := sampleDrawScore(rng)
		return domain.MatchResult{Score: domain.Score{Home: g, Away: g}}, nil
	default:
		w, l := sampleWinScore(rng)
		return domain.MatchResult{Score: domain.Score{Home: l, Away: w}}, nil
	}
}

var _ domain.MatchPredictor = (*WeightedRandom)(nil)
