// Package league contains the orchestration service plus the Premier
// League scoring and sorting rules.
package league

import (
	"sort"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// PremierScorer awards Premier League points: 3 for a win, 1 each for
// a draw, 0 for a loss.
type PremierScorer struct{}

// Points returns (home, away) points for a played match result.
func (PremierScorer) Points(r domain.MatchResult) (home, away int) {
	switch {
	case r.Score.Home > r.Score.Away:
		return 3, 0
	case r.Score.Home < r.Score.Away:
		return 0, 3
	default:
		return 1, 1
	}
}

var _ domain.Scorer = (*PremierScorer)(nil)

// PremierSorter orders standings by the Premier League chain: points,
// goal difference, goals for, then head-to-head among the level teams,
// with team ID as the final deterministic fallback.
type PremierSorter struct{}

// Sort orders rows in place. played is the season's played matches,
// needed for head-to-head; it must not be mutated.
func (PremierSorter) Sort(rows []domain.TableRow, played []domain.Match) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Points != b.Points {
			return a.Points > b.Points
		}
		if a.GoalDiff() != b.GoalDiff() {
			return a.GoalDiff() > b.GoalDiff()
		}
		return a.GoalsFor > b.GoalsFor
	})

	// Within each run of teams level on points, GD, and GF, settle the
	// order by a head-to-head mini-league among just those teams. Doing
	// it per group rather than pairwise in the comparator keeps the
	// result well-defined: pairwise H2H can be cyclic (A>B>C>A) when
	// three or more teams are level.
	for lo := 0; lo < len(rows); {
		hi := lo + 1
		for hi < len(rows) && levelOnPrimary(rows[lo], rows[hi]) {
			hi++
		}
		if hi-lo > 1 {
			breakTieByH2H(rows[lo:hi], played)
		}
		lo = hi
	}
}

var _ domain.TableSorter = (*PremierSorter)(nil)

// levelOnPrimary reports whether two rows tie on every criterion above
// head-to-head.
func levelOnPrimary(a, b domain.TableRow) bool {
	return a.Points == b.Points && a.GoalDiff() == b.GoalDiff() && a.GoalsFor == b.GoalsFor
}

// breakTieByH2H reorders a group of level teams by the points they took
// off each other, then by team ID. Matches against teams outside the
// group don't count.
func breakTieByH2H(group []domain.TableRow, played []domain.Match) {
	inGroup := make(map[int64]bool, len(group))
	for _, r := range group {
		inGroup[r.Team.ID] = true
	}
	var scorer PremierScorer
	h2h := make(map[int64]int, len(group))
	for _, m := range played {
		if !m.Played || !inGroup[m.Fixture.HomeID] || !inGroup[m.Fixture.AwayID] {
			continue
		}
		hp, ap := scorer.Points(domain.MatchResult{Score: m.Score})
		h2h[m.Fixture.HomeID] += hp
		h2h[m.Fixture.AwayID] += ap
	}
	sort.SliceStable(group, func(i, j int) bool {
		if pi, pj := h2h[group[i].Team.ID], h2h[group[j].Team.ID]; pi != pj {
			return pi > pj
		}
		return group[i].Team.ID < group[j].Team.ID
	})
}
