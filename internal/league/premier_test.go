package league

import (
	"testing"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func TestPremierScorer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		home, away   int
		wantH, wantA int
	}{
		{"home win 1-0", 1, 0, 3, 0},
		{"home win 3-1", 3, 1, 3, 0},
		{"away win 0-1", 0, 1, 0, 3},
		{"away win 1-2", 1, 2, 0, 3},
		{"draw 0-0", 0, 0, 1, 1},
		{"draw 2-2", 2, 2, 1, 1},
	}
	s := PremierScorer{}
	for _, tt := range cases {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h, a := s.Points(domain.MatchResult{Score: domain.Score{Home: tt.home, Away: tt.away}})
			if h != tt.wantH || a != tt.wantA {
				t.Errorf("Points(%d-%d) = (%d,%d), want (%d,%d)",
					tt.home, tt.away, h, a, tt.wantH, tt.wantA)
			}
		})
	}
}

func TestPremierSorterByPoints(t *testing.T) {
	t.Parallel()
	rows := []domain.TableRow{
		{Team: domain.Team{ID: 1, Name: "A"}, Points: 3},
		{Team: domain.Team{ID: 2, Name: "B"}, Points: 9},
		{Team: domain.Team{ID: 3, Name: "C"}, Points: 6},
	}
	PremierSorter{}.Sort(rows, nil)
	want := []int64{2, 3, 1}
	for i, w := range want {
		if rows[i].Team.ID != w {
			t.Errorf("position %d: got team %d, want %d", i, rows[i].Team.ID, w)
		}
	}
}

func TestPremierSorterByGoalDiff(t *testing.T) {
	t.Parallel()
	rows := []domain.TableRow{
		{Team: domain.Team{ID: 1, Name: "A"}, Points: 6, GoalsFor: 5, GoalsAgainst: 4}, // GD +1
		{Team: domain.Team{ID: 2, Name: "B"}, Points: 6, GoalsFor: 8, GoalsAgainst: 2}, // GD +6
	}
	PremierSorter{}.Sort(rows, nil)
	if rows[0].Team.ID != 2 {
		t.Errorf("expected team 2 first (better GD), got %d", rows[0].Team.ID)
	}
}

func TestPremierSorterByGoalsFor(t *testing.T) {
	t.Parallel()
	rows := []domain.TableRow{
		{Team: domain.Team{ID: 1, Name: "A"}, Points: 6, GoalsFor: 5, GoalsAgainst: 4}, // GD +1
		{Team: domain.Team{ID: 2, Name: "B"}, Points: 6, GoalsFor: 7, GoalsAgainst: 6}, // GD +1, more GF
	}
	PremierSorter{}.Sort(rows, nil)
	if rows[0].Team.ID != 2 {
		t.Errorf("expected team 2 first (more GF), got %d", rows[0].Team.ID)
	}
}

func TestPremierSorterByH2H(t *testing.T) {
	t.Parallel()
	// Two teams tied on points, GD, GF. H2H decides: team 2 beat team 1.
	rows := []domain.TableRow{
		{Team: domain.Team{ID: 1, Name: "A"}, Points: 3, GoalsFor: 2, GoalsAgainst: 2},
		{Team: domain.Team{ID: 2, Name: "B"}, Points: 3, GoalsFor: 2, GoalsAgainst: 2},
	}
	played := []domain.Match{
		{
			Fixture: domain.Fixture{HomeID: 2, AwayID: 1, Week: 1},
			Played:  true,
			Score:   domain.Score{Home: 1, Away: 0},
		},
	}
	PremierSorter{}.Sort(rows, played)
	if rows[0].Team.ID != 2 {
		t.Errorf("expected team 2 first (won H2H), got %d", rows[0].Team.ID)
	}
}

func TestPremierSorterH2HCycleIsDeterministic(t *testing.T) {
	t.Parallel()
	// Three teams level on points/GD/GF with a cyclic head-to-head:
	// 1 beat 2, 2 beat 3, 3 beat 1. Each took 3 H2H points, so the group
	// stays tied and falls back to team ID. The point is that it settles
	// to one stable order instead of depending on input order.
	base := []domain.TableRow{
		{Team: domain.Team{ID: 3}, Points: 3, GoalsFor: 1, GoalsAgainst: 1},
		{Team: domain.Team{ID: 1}, Points: 3, GoalsFor: 1, GoalsAgainst: 1},
		{Team: domain.Team{ID: 2}, Points: 3, GoalsFor: 1, GoalsAgainst: 1},
	}
	played := []domain.Match{
		{Fixture: domain.Fixture{HomeID: 1, AwayID: 2}, Played: true, Score: domain.Score{Home: 1, Away: 0}},
		{Fixture: domain.Fixture{HomeID: 2, AwayID: 3}, Played: true, Score: domain.Score{Home: 1, Away: 0}},
		{Fixture: domain.Fixture{HomeID: 3, AwayID: 1}, Played: true, Score: domain.Score{Home: 1, Away: 0}},
	}
	rows := append([]domain.TableRow(nil), base...)
	PremierSorter{}.Sort(rows, played)
	for i, want := range []int64{1, 2, 3} {
		if rows[i].Team.ID != want {
			t.Errorf("position %d: got %d, want %d", i, rows[i].Team.ID, want)
		}
	}
}

func TestPremierSorterByTeamIDFallback(t *testing.T) {
	t.Parallel()
	// Totally tied: order by TeamID asc.
	rows := []domain.TableRow{
		{Team: domain.Team{ID: 3, Name: "C"}, Points: 1, GoalsFor: 1, GoalsAgainst: 1},
		{Team: domain.Team{ID: 1, Name: "A"}, Points: 1, GoalsFor: 1, GoalsAgainst: 1},
		{Team: domain.Team{ID: 2, Name: "B"}, Points: 1, GoalsFor: 1, GoalsAgainst: 1},
	}
	PremierSorter{}.Sort(rows, nil)
	for i, want := range []int64{1, 2, 3} {
		if rows[i].Team.ID != want {
			t.Errorf("position %d: got %d, want %d", i, rows[i].Team.ID, want)
		}
	}
}
