package league

import (
	"testing"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func TestComputeStandingsEmpty(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A"},
		{ID: 2, Name: "B"},
	}
	rows := computeStandings(nil, teams, PremierScorer{}, PremierSorter{})
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	for _, r := range rows {
		if r.Points != 0 || r.Played != 0 {
			t.Errorf("team %d: want zero stats, got %+v", r.Team.ID, r)
		}
	}
}

func TestComputeStandingsFourTeams(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{
		{ID: 1, Name: "A"},
		{ID: 2, Name: "B"},
		{ID: 3, Name: "C"},
		{ID: 4, Name: "D"},
	}
	// One round-robin worth of results (3 weeks, 6 matches).
	matches := []domain.Match{
		{Fixture: domain.Fixture{HomeID: 1, AwayID: 2, Week: 1}, Played: true, Score: domain.Score{Home: 2, Away: 1}},
		{Fixture: domain.Fixture{HomeID: 3, AwayID: 4, Week: 1}, Played: true, Score: domain.Score{Home: 1, Away: 1}},
		{Fixture: domain.Fixture{HomeID: 1, AwayID: 3, Week: 2}, Played: true, Score: domain.Score{Home: 3, Away: 0}},
		{Fixture: domain.Fixture{HomeID: 2, AwayID: 4, Week: 2}, Played: true, Score: domain.Score{Home: 0, Away: 2}},
		{Fixture: domain.Fixture{HomeID: 1, AwayID: 4, Week: 3}, Played: true, Score: domain.Score{Home: 1, Away: 1}},
		{Fixture: domain.Fixture{HomeID: 2, AwayID: 3, Week: 3}, Played: true, Score: domain.Score{Home: 2, Away: 2}},
	}
	rows := computeStandings(matches, teams, PremierScorer{}, PremierSorter{})

	// Hand calculation:
	// Team 1: W vs 2 (3), W vs 3 (3), D vs 4 (1) = 7 pts. GF=6 GA=2.
	// Team 2: L vs 1 (0), L vs 4 (0), D vs 3 (1) = 1 pt.  GF=3 GA=6.
	// Team 3: D vs 4 (1), L vs 1 (0), D vs 2 (1) = 2 pts. GF=3 GA=6.
	// Team 4: D vs 3 (1), W vs 2 (3), D vs 1 (1) = 5 pts. GF=4 GA=2.
	// Order: 1 (7), 4 (5), 3 (2 pts, GD -3, GF 3, H2H 3 drew 4), 2 (1 pt).
	wantOrder := []int64{1, 4, 3, 2}
	wantPts := map[int64]int{1: 7, 4: 5, 3: 2, 2: 1}
	wantGF := map[int64]int{1: 6, 4: 4, 3: 3, 2: 3}
	wantGA := map[int64]int{1: 2, 4: 2, 3: 6, 2: 6}

	for i, want := range wantOrder {
		got := rows[i]
		if got.Team.ID != want {
			t.Errorf("position %d: got team %d, want %d", i, got.Team.ID, want)
		}
		if got.Points != wantPts[got.Team.ID] {
			t.Errorf("team %d points = %d, want %d", got.Team.ID, got.Points, wantPts[got.Team.ID])
		}
		if got.GoalsFor != wantGF[got.Team.ID] {
			t.Errorf("team %d GF = %d, want %d", got.Team.ID, got.GoalsFor, wantGF[got.Team.ID])
		}
		if got.GoalsAgainst != wantGA[got.Team.ID] {
			t.Errorf("team %d GA = %d, want %d", got.Team.ID, got.GoalsAgainst, wantGA[got.Team.ID])
		}
	}
}

func TestComputeStandingsIgnoresUnplayed(t *testing.T) {
	t.Parallel()
	teams := []domain.Team{{ID: 1, Name: "A"}, {ID: 2, Name: "B"}}
	matches := []domain.Match{
		{Fixture: domain.Fixture{HomeID: 1, AwayID: 2, Week: 1}, Played: false},
	}
	rows := computeStandings(matches, teams, PremierScorer{}, PremierSorter{})
	for _, r := range rows {
		if r.Played != 0 {
			t.Errorf("team %d should not count unplayed match", r.Team.ID)
		}
	}
}
