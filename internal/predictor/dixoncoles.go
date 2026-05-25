package predictor

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"sync"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// teamProfile holds a team's Dixon-Coles attack and defense
// multipliers, both relative to the league average of 1.0. Higher
// attack scores more; lower defense concedes less.
type teamProfile struct {
	Attack  float64
	Defense float64
}

// seedProfiles are real attack/defense parameters from Premier League
// 2024-25 goal data (Wikipedia final table, league mean 1.467 goals per
// team per match over 380 games):
//
//	attack  = (GF / 38) / 1.467
//	defense = (GA / 38) / 1.467
//
// So attack 1.5 means 50% more goals than average; defense 0.6 means
// 40% fewer conceded. Attack and defense are independent here (Arsenal
// had the best defense, Liverpool the best attack), unlike the older
// symmetric model that tied them together. Teams not listed fall back
// to the strength-derived formulas below, so synthetic rosters work too.
var seedProfiles = map[string]teamProfile{
	"Arsenal":         {Attack: 1.238, Defense: 0.610},
	"Liverpool":       {Attack: 1.542, Defense: 0.736},
	"Manchester City": {Attack: 1.292, Defense: 0.789},
	"Chelsea":         {Attack: 1.148, Defense: 0.772},
}

// DixonColes is a bivariate Poisson MatchPredictor with the Dixon-Coles
// low-score correction.
//
//	lambda_home = base_goals * attack[home] * defense[away] * home_adv
//	lambda_away = base_goals * attack[away] * defense[home]
//	P(h, a)     = tau(h, a) * Poisson(h | lambda_h) * Poisson(a | lambda_a)
//
// Plain independent Poisson overstates the gap between the low-score
// cells, so the tau correction reweights the four smallest scorelines
// toward observed PL frequencies:
//
//	tau(0,0) = 1 - lambda_h * lambda_a * rho
//	tau(0,1) = 1 + lambda_h * rho
//	tau(1,0) = 1 + lambda_a * rho
//	tau(1,1) = 1 - rho
//
// For teams without a seedProfile, attack and defense come from
// team.Strength via an exponential of the gap from average (so an
// average team lands at 1.0 on both). With only 12 matches a season,
// fitting real parameters would be hopeless, hence the formula.
//
// PredictMatch is goroutine safe via the RNG lock; sampleMatch takes an
// external RNG and needs none. The score matrix is rebuilt per call
// because lambda depends on the matchup.
//
// Reference: Dixon and Coles (1997), "Modelling Association Football
// Scores and Inefficiencies in the Football Betting Market".
type DixonColes struct {
	cfg DixonColesConfig
	mu  sync.Mutex
	rng *rand.Rand
}

// DixonColesConfig holds the tunables. Zero value is not useful; use
// DefaultDixonColesConfig.
type DixonColesConfig struct {
	BaseGoals     float64 // baseline lambda for an average matchup
	HomeAdvantage float64 // multiplicative home edge applied to home lambda
	AttackScale   float64 // strength to attack exponent scale
	DefenseScale  float64 // strength to defense exponent scale
	MidStrength   int     // strength value mapping to attack=defense=1.0
	Rho           float64 // low score correlation parameter, typically -0.18
	MaxGoals      int     // ceiling for the joint probability matrix
}

// Defaults calibrated against published PL fits and recent averages:
//
//	BaseGoals     = 1.23   away mean goals/match, PL 2024-25 (home mean
//	                       1.53 falls out of BaseGoals * HomeAdvantage)
//	HomeAdvantage = 1.25   matches 1.53/1.23 and penaltyblog's PL 2019-20
//	                       fit of exp(0.231) = 1.26
//	AttackScale   = 1.0    spreads attack over ~0.7-1.5 across strength 0-100
//	DefenseScale  = 1.0    symmetric with attack
//	MidStrength   = 50     pivot of the 1..100 strength scale
//	Rho           = -0.08  penaltyblog PL 2019-20 fit was -0.079; literature
//	                       sits in -0.03 to -0.15
//	MaxGoals      = 10     covers >99.99% of the mass at PL scoring rates
//
// Sources: penaltyblog Dixon-Coles docs
// (https://docs.pena.lt/y/models/dixon_coles.html) and FootyStats PL
// 2024-25 averages.
const (
	DefaultDCBaseGoals     = 1.23
	DefaultDCHomeAdvantage = 1.25
	DefaultDCAttackScale   = 1.0
	DefaultDCDefenseScale  = 1.0
	DefaultDCMidStrength   = 50
	DefaultDCRho           = -0.08
	DefaultDCMaxGoals      = 10
)

// DefaultDixonColesConfig returns the production configuration.
func DefaultDixonColesConfig() DixonColesConfig {
	return DixonColesConfig{
		BaseGoals:     DefaultDCBaseGoals,
		HomeAdvantage: DefaultDCHomeAdvantage,
		AttackScale:   DefaultDCAttackScale,
		DefenseScale:  DefaultDCDefenseScale,
		MidStrength:   DefaultDCMidStrength,
		Rho:           DefaultDCRho,
		MaxGoals:      DefaultDCMaxGoals,
	}
}

// NewDixonColes constructs the predictor with a given seed.
func NewDixonColes(cfg DixonColesConfig, seed uint64) *DixonColes {
	if cfg.MaxGoals <= 0 {
		cfg.MaxGoals = DefaultDCMaxGoals
	}
	return &DixonColes{
		cfg: cfg,
		rng: newRNG(seed),
	}
}

// DefaultDixonColes returns a DixonColes with the standard
// configuration. Pass time.Now().UnixNano() for a fresh seed.
func DefaultDixonColes(seed uint64) *DixonColes {
	return NewDixonColes(DefaultDixonColesConfig(), seed)
}

// attack returns the team's attack multiplier: its seedProfile if we
// have one, otherwise the strength-derived fallback.
func (p *DixonColes) attack(t domain.Team) float64 {
	if profile, ok := seedProfiles[t.Name]; ok {
		return profile.Attack
	}
	return p.attackByStrength(int(t.Strength))
}

// defense returns the team's defense multiplier (lower is better),
// seedProfile first, then a strength-derived fallback. The fallback
// treats attack and defense as mirror images, a simplification we only
// reach for teams we have no data on.
func (p *DixonColes) defense(t domain.Team) float64 {
	if profile, ok := seedProfiles[t.Name]; ok {
		return profile.Defense
	}
	return p.defenseByStrength(int(t.Strength))
}

// attackByStrength is the fallback formula for teams not in
// seedProfiles. Strength of MidStrength maps to 1.0.
func (p *DixonColes) attackByStrength(strength int) float64 {
	return math.Exp(float64(strength-p.cfg.MidStrength) * p.cfg.AttackScale / 100)
}

// defenseByStrength is the fallback formula for teams not in
// seedProfiles.
func (p *DixonColes) defenseByStrength(strength int) float64 {
	return math.Exp(-float64(strength-p.cfg.MidStrength) * p.cfg.DefenseScale / 100)
}

// lambdas returns the expected goals for both sides.
func (p *DixonColes) lambdas(home, away domain.Team) (lambdaHome, lambdaAway float64) {
	aH, aA := p.attack(home), p.attack(away)
	dH, dA := p.defense(home), p.defense(away)
	lambdaHome = p.cfg.BaseGoals * aH * dA * p.cfg.HomeAdvantage
	lambdaAway = p.cfg.BaseGoals * aA * dH
	return
}

// PredictMatch samples a scoreline using the predictor's own RNG,
// guarded by the lock for concurrent callers.
func (p *DixonColes) PredictMatch(_ context.Context, home, away domain.Team) (domain.MatchResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sampleMatch(p.rng, home, away)
}

// sampleMatch draws a scoreline from the bivariate Poisson with the
// Dixon-Coles correction using the supplied RNG. Monte Carlo calls it
// directly with a per-simulation RNG; it touches no shared mutable
// state, so those parallel calls need no lock.
func (p *DixonColes) sampleMatch(rng *rand.Rand, home, away domain.Team) (domain.MatchResult, error) {
	if home.Strength == 0 && away.Strength == 0 {
		return domain.MatchResult{}, errors.New("dixoncoles: both teams have zero strength")
	}
	lh, la := p.lambdas(home, away)
	h, a := sampleMatrix(rng, p.scoreMatrix(lh, la))
	return domain.MatchResult{Score: domain.Score{Home: h, Away: a}}, nil
}

// scoreMatrix builds the joint score probability matrix with the
// Dixon-Coles tau correction applied and normalised to sum to 1.
// Cell (h, a) holds P(home scores h AND away scores a).
func (p *DixonColes) scoreMatrix(lambdaH, lambdaA float64) [][]float64 {
	n := p.cfg.MaxGoals + 1
	matrix := make([][]float64, n)

	poissonH := make([]float64, n)
	poissonA := make([]float64, n)
	for k := 0; k < n; k++ {
		poissonH[k] = poissonPMF(k, lambdaH)
		poissonA[k] = poissonPMF(k, lambdaA)
	}

	var total float64
	for h := 0; h < n; h++ {
		row := make([]float64, n)
		for a := 0; a < n; a++ {
			tau := 1.0
			switch {
			case h == 0 && a == 0:
				tau = 1 - lambdaH*lambdaA*p.cfg.Rho
			case h == 0 && a == 1:
				tau = 1 + lambdaH*p.cfg.Rho
			case h == 1 && a == 0:
				tau = 1 + lambdaA*p.cfg.Rho
			case h == 1 && a == 1:
				tau = 1 - p.cfg.Rho
			}
			if tau < 0 {
				// The rho constraint can be violated for extreme
				// lambdas. Clamp to keep probabilities non-negative.
				tau = 0
			}
			row[a] = tau * poissonH[h] * poissonA[a]
			total += row[a]
		}
		matrix[h] = row
	}

	if total > 0 {
		for h := 0; h < n; h++ {
			for a := 0; a < n; a++ {
				matrix[h][a] /= total
			}
		}
	}
	return matrix
}

// poissonPMF returns P(X = k) where X ~ Poisson(lambda).
// Computed in log space for numerical stability when lambda is large.
func poissonPMF(k int, lambda float64) float64 {
	if lambda <= 0 {
		if k == 0 {
			return 1
		}
		return 0
	}
	if k == 0 {
		return math.Exp(-lambda)
	}
	logP := -lambda + float64(k)*math.Log(lambda) - logFactorial(k)
	return math.Exp(logP)
}

// logFactorial returns log(k!). Linear iteration is fine for k up to
// MaxGoals (10 by default). For larger k a Lanczos approximation
// would be more appropriate.
func logFactorial(k int) float64 {
	if k < 2 {
		return 0
	}
	var sum float64
	for i := 2; i <= k; i++ {
		sum += math.Log(float64(i))
	}
	return sum
}

// sampleMatrix draws (homeGoals, awayGoals) from the joint
// distribution. It remembers the last non-zero cell so that if rounding
// leaves the cumulative sum a hair below u, it returns a likely
// scoreline rather than the near-impossible (MaxGoals, MaxGoals) corner.
func sampleMatrix(rng *rand.Rand, matrix [][]float64) (int, int) {
	u := rng.Float64()
	var (
		cum          float64
		lastH, lastA int
		seenNonZero  bool
	)
	for h := 0; h < len(matrix); h++ {
		for a := 0; a < len(matrix[h]); a++ {
			cum += matrix[h][a]
			if u <= cum {
				return h, a
			}
			if matrix[h][a] > 0 {
				lastH, lastA = h, a
				seenNonZero = true
			}
		}
	}
	if seenNonZero {
		return lastH, lastA
	}
	return 0, 0
}

var _ domain.MatchPredictor = (*DixonColes)(nil)
