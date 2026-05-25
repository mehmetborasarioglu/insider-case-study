package domain

// ComputeStandings builds the league table from the played matches and
// the roster. Only played matches count. The sorter gets the same
// played slice so it can resolve head-to-head ties. It lives in domain,
// not the service, so predictors can build standings without depending
// on the service layer.
func ComputeStandings(played []Match, teams []Team, scorer Scorer, sorter TableSorter) []TableRow {
	rows := make([]TableRow, len(teams))
	byID := make(map[int64]*TableRow, len(teams))
	for i, t := range teams {
		rows[i] = TableRow{Team: t}
		byID[t.ID] = &rows[i]
	}

	for _, m := range played {
		if !m.Played {
			continue
		}
		h := byID[m.Fixture.HomeID]
		a := byID[m.Fixture.AwayID]
		if h == nil || a == nil {
			// Match references a team outside the roster. Skip rather
			// than panic so callers can pass partial team lists safely.
			continue
		}
		h.Played++
		a.Played++
		h.GoalsFor += m.Score.Home
		h.GoalsAgainst += m.Score.Away
		a.GoalsFor += m.Score.Away
		a.GoalsAgainst += m.Score.Home
		hp, ap := scorer.Points(MatchResult{Score: m.Score})
		h.Points += hp
		a.Points += ap
		switch {
		case m.Score.Home > m.Score.Away:
			h.Wins++
			a.Losses++
		case m.Score.Home < m.Score.Away:
			a.Wins++
			h.Losses++
		default:
			h.Draws++
			a.Draws++
		}
	}

	sorter.Sort(rows, played)
	return rows
}
