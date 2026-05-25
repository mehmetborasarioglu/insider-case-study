package predictor

import "math/rand/v2"

// newRNG builds a PCG source from one seed. The golden-ratio xor gives
// PCG a well-mixed second stream value, so predictors seeded alike
// don't share a sequence.
func newRNG(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, seed^0x9E3779B97F4A7C15))
}

// These two helpers turn a decided outcome (a win or a draw) into a
// concrete scoreline. The buckets roughly track how often each result
// shows up in real Premier League matches. Shared by the predictors
// that pick an outcome first and a scoreline second (WeightedRandom,
// Elo), so the goal distribution stays consistent between them.

// sampleWinScore returns plausible goal counts for the winner and loser.
func sampleWinScore(rng *rand.Rand) (winner, loser int) {
	switch rng.IntN(10) {
	case 0, 1, 2:
		return 1, 0
	case 3, 4, 5:
		return 2, 0
	case 6, 7:
		return 2, 1
	case 8:
		return 3, 1
	default:
		return 3, 2
	}
}

// sampleDrawScore returns the goals each side scores in a draw.
func sampleDrawScore(rng *rand.Rand) int {
	switch rng.IntN(10) {
	case 0, 1, 2, 3:
		return 0
	case 4, 5, 6, 7:
		return 1
	case 8:
		return 2
	default:
		return 3
	}
}
