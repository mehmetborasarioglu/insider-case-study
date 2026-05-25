package league

import "github.com/mehmetborasarioglu/insider-case-study/internal/domain"

// computeStandings is a thin alias for domain.ComputeStandings. Kept
// inside the league package so existing call sites stay unchanged.
func computeStandings(played []domain.Match, teams []domain.Team, scorer domain.Scorer, sorter domain.TableSorter) []domain.TableRow {
	return domain.ComputeStandings(played, teams, scorer, sorter)
}
