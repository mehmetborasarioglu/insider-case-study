package predictor

import (
	"sort"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// testScorer is a Premier League style 3/1/0 scorer used by predictor
// tests. Kept local so the predictor package does not import league.
type testScorer struct{}

func (testScorer) Points(r domain.MatchResult) (int, int) {
	switch {
	case r.Score.Home > r.Score.Away:
		return 3, 0
	case r.Score.Home < r.Score.Away:
		return 0, 3
	default:
		return 1, 1
	}
}

// testSorter orders the table by points, then goal difference, then
// TeamID ascending. The predictor tests do not exercise H2H or GF
// tiebreakers, so this minimal ordering is sufficient.
type testSorter struct{}

func (testSorter) Sort(rows []domain.TableRow, _ []domain.Match) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Points != rows[j].Points {
			return rows[i].Points > rows[j].Points
		}
		if rows[i].GoalDiff() != rows[j].GoalDiff() {
			return rows[i].GoalDiff() > rows[j].GoalDiff()
		}
		return rows[i].Team.ID < rows[j].Team.ID
	})
}
