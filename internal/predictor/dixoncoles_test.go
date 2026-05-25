package predictor

import (
	"context"
	"math"
	"testing"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func TestPoissonPMFSumsToOne(t *testing.T) {
	t.Parallel()
	for _, lambda := range []float64{0.5, 1.0, 1.5, 2.5, 3.5} {
		var sum float64
		for k := 0; k < 30; k++ {
			sum += poissonPMF(k, lambda)
		}
		if math.Abs(sum-1.0) > 1e-6 {
			t.Errorf("Poisson(%v) PMF sum over k<30 = %v, want ~1.0", lambda, sum)
		}
	}
}

func TestPoissonPMFMatchesKnownValues(t *testing.T) {
	t.Parallel()
	// P(X=0 | lambda=1) = e^-1 ~ 0.3678
	if got := poissonPMF(0, 1.0); math.Abs(got-math.Exp(-1)) > 1e-9 {
		t.Errorf("P(0|1) = %v, want %v", got, math.Exp(-1))
	}
	// P(X=2 | lambda=2) = e^-2 * 4 / 2 = 2*e^-2 ~ 0.2707
	want := 2 * math.Exp(-2)
	if got := poissonPMF(2, 2.0); math.Abs(got-want) > 1e-9 {
		t.Errorf("P(2|2) = %v, want %v", got, want)
	}
}

func TestDixonColesLambdaOrdering(t *testing.T) {
	t.Parallel()
	p := DefaultDixonColes(1)
	strong := domain.Team{ID: 1, Name: "Strong", Strength: 90}
	weak := domain.Team{ID: 2, Name: "Weak", Strength: 50}

	// Strong home vs weak away: home expected to outscore away.
	lh, la := p.lambdas(strong, weak)
	if !(lh > la) {
		t.Errorf("strong home: lh=%v should be > la=%v", lh, la)
	}
	// Reverse: weak home vs strong away. Home edge usually still
	// gives weak side more goals than the away strong side here only
	// if the strength gap is small; with 40 points apart and 0.5
	// scale plus home_adv 1.3, the strong away side should still
	// outscore weak home.
	lh2, la2 := p.lambdas(weak, strong)
	if !(la2 > lh2) {
		t.Errorf("weak home vs strong away: la=%v should outscore lh=%v with 40-point gap", la2, lh2)
	}
	// Equal teams, home edge alone: lh > la.
	even := domain.Team{ID: 3, Name: "Even", Strength: 50}
	lh3, la3 := p.lambdas(even, even)
	if !(lh3 > la3) {
		t.Errorf("equal teams home effect: lh=%v should be > la=%v", lh3, la3)
	}
}

func TestDixonColesScoreMatrixSumsToOne(t *testing.T) {
	t.Parallel()
	p := DefaultDixonColes(1)
	for _, pair := range [][2]float64{
		{1.5, 1.2},
		{0.8, 0.9},
		{2.5, 1.8},
		{3.0, 2.5},
	} {
		m := p.scoreMatrix(pair[0], pair[1])
		var sum float64
		for h := range m {
			for a := range m[h] {
				sum += m[h][a]
			}
		}
		if math.Abs(sum-1.0) > 1e-6 {
			t.Errorf("matrix sum for lambda=%v: %v, want ~1.0", pair, sum)
		}
	}
}

func TestDixonColesLowScoreCorrectionMovesProbabilities(t *testing.T) {
	t.Parallel()
	// Compare DC corrected matrix to a no-correction baseline by
	// flipping rho to 0. The corrected (0,0) cell should differ from
	// the pure-Poisson product, otherwise the correction isn't firing.
	cfg := DefaultDixonColesConfig()
	pCorrected := NewDixonColes(cfg, 1)
	cfg.Rho = 0
	pPlain := NewDixonColes(cfg, 1)

	lh, la := 1.5, 1.2
	mc := pCorrected.scoreMatrix(lh, la)
	mp := pPlain.scoreMatrix(lh, la)

	if mc[0][0] == mp[0][0] {
		t.Errorf("DC tau correction should shift P(0,0). corrected=%v plain=%v",
			mc[0][0], mp[0][0])
	}
	if mc[1][1] == mp[1][1] {
		t.Errorf("DC tau correction should shift P(1,1). corrected=%v plain=%v",
			mc[1][1], mp[1][1])
	}
	// Negative rho lifts (0,0) and (1,1) (negative correlation in low
	// scores means low-low pairs are more common than independent
	// Poisson would predict).
	if !(mc[1][1] > mp[1][1]) {
		t.Errorf("with negative rho, P(1,1) should rise: corrected=%v plain=%v", mc[1][1], mp[1][1])
	}
}

func TestDixonColesPredictMatchProducesPlausibleScores(t *testing.T) {
	t.Parallel()
	p := DefaultDixonColes(42)
	home := domain.Team{ID: 1, Name: "Home", Strength: 80}
	away := domain.Team{ID: 2, Name: "Away", Strength: 80}

	var homeTotal, awayTotal int
	const n = 5000
	for i := 0; i < n; i++ {
		res, err := p.PredictMatch(context.Background(), home, away)
		if err != nil {
			t.Fatalf("predict: %v", err)
		}
		if res.Score.Home < 0 || res.Score.Away < 0 {
			t.Errorf("negative goals: %+v", res.Score)
		}
		if res.Score.Home > 15 || res.Score.Away > 15 {
			t.Errorf("implausibly high score: %+v", res.Score)
		}
		homeTotal += res.Score.Home
		awayTotal += res.Score.Away
	}
	meanHome := float64(homeTotal) / float64(n)
	meanAway := float64(awayTotal) / float64(n)
	// With equal strengths, home should outscore away by the home
	// advantage factor. Both means should land near the PL average.
	if meanHome < 1.2 || meanHome > 2.5 {
		t.Errorf("mean home goals %v outside plausible PL range [1.2, 2.5]", meanHome)
	}
	if meanAway < 0.9 || meanAway > 2.0 {
		t.Errorf("mean away goals %v outside plausible PL range [0.9, 2.0]", meanAway)
	}
	if !(meanHome > meanAway) {
		t.Errorf("with home advantage, mean home (%v) should exceed mean away (%v)", meanHome, meanAway)
	}
}

func TestDixonColesUsesSeedProfilesForKnownTeams(t *testing.T) {
	t.Parallel()
	p := DefaultDixonColes(1)
	arsenal := domain.Team{ID: 1, Name: "Arsenal", Strength: 50} // strength 50 would yield attack=1, defense=1 via formula
	gotAttack := p.attack(arsenal)
	gotDefense := p.defense(arsenal)
	// Real PL 2024-25 derived values should win over the formula.
	if math.Abs(gotAttack-1.238) > 1e-6 {
		t.Errorf("Arsenal attack = %v, want 1.238 from PL 2024-25 data", gotAttack)
	}
	if math.Abs(gotDefense-0.610) > 1e-6 {
		t.Errorf("Arsenal defense = %v, want 0.610 from PL 2024-25 data", gotDefense)
	}
}

func TestDixonColesFallsBackToFormulaForUnknownTeams(t *testing.T) {
	t.Parallel()
	p := DefaultDixonColes(1)
	mystery := domain.Team{ID: 99, Name: "Mystery FC", Strength: 50}
	// Strength 50 = MidStrength means both attack and defense from formula = 1.0
	if got := p.attack(mystery); math.Abs(got-1.0) > 1e-9 {
		t.Errorf("Mystery FC attack = %v, want 1.0 from formula fallback", got)
	}
	if got := p.defense(mystery); math.Abs(got-1.0) > 1e-9 {
		t.Errorf("Mystery FC defense = %v, want 1.0 from formula fallback", got)
	}
}

func TestDixonColesArsenalDefenseIndependentOfAttack(t *testing.T) {
	t.Parallel()
	// The point of the seed profile split: Arsenal had elite defense
	// (0.610) but only decent attack (1.238). Under the old symmetric
	// reciprocal model, defense would have been forced to 1/1.238 =
	// 0.808 -- way worse than reality. Verify the new path produces
	// the real value.
	p := DefaultDixonColes(1)
	arsenal := domain.Team{ID: 1, Name: "Arsenal", Strength: 50}
	a := p.attack(arsenal)
	d := p.defense(arsenal)
	reciprocal := 1.0 / a
	if math.Abs(d-reciprocal) < 0.05 {
		t.Errorf("Arsenal defense %v is suspiciously close to 1/attack %v; the symmetric assumption should be broken", d, reciprocal)
	}
	if d >= reciprocal {
		t.Errorf("Arsenal defense %v should be BETTER (lower) than reciprocal %v from old symmetric model", d, reciprocal)
	}
}

func TestDixonColesPredictMatchZeroStrengthError(t *testing.T) {
	t.Parallel()
	p := DefaultDixonColes(1)
	_, err := p.PredictMatch(context.Background(),
		domain.Team{ID: 1, Strength: 0},
		domain.Team{ID: 2, Strength: 0},
	)
	if err == nil {
		t.Error("expected error when both teams have zero strength")
	}
}

func TestDixonColesConcurrent(t *testing.T) {
	t.Parallel()
	p := DefaultDixonColes(1)
	home := domain.Team{ID: 1, Name: "Home", Strength: 80}
	away := domain.Team{ID: 2, Name: "Away", Strength: 70}
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			for j := 0; j < 500; j++ {
				if _, err := p.PredictMatch(context.Background(), home, away); err != nil {
					t.Errorf("predict: %v", err)
				}
			}
			done <- struct{}{}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}
