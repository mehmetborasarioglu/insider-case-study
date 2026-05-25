package scheduler

import (
	"testing"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func mkTeams(n int) []domain.Team {
	out := make([]domain.Team, n)
	for i := 0; i < n; i++ {
		out[i] = domain.Team{ID: int64(i + 1), Name: string(rune('A' + i)), Strength: 50}
	}
	return out
}

func TestRoundRobinPrecondition(t *testing.T) {
	t.Parallel()
	r := New()
	cases := []struct {
		name string
		n    int
		want bool
	}{
		{"zero teams", 0, false},
		{"one team", 1, false},
		{"three teams (odd)", 3, false},
		{"two teams", 2, true},
		{"four teams", 4, true},
		{"six teams", 6, true},
	}
	for _, tt := range cases {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := r.Generate(mkTeams(tt.n))
			if tt.want && got == nil {
				t.Fatalf("expected fixtures, got nil")
			}
			if !tt.want && got != nil {
				t.Fatalf("expected nil, got %d fixtures", len(got))
			}
		})
	}
}

func TestRoundRobinStructure(t *testing.T) {
	t.Parallel()
	r := New()

	for _, n := range []int{2, 4, 6, 8} {
		n := n
		t.Run("n="+string(rune('0'+n)), func(t *testing.T) {
			t.Parallel()
			teams := mkTeams(n)
			plans := r.Generate(teams)

			// Total matches: n*(n-1).
			if got, want := len(plans), n*(n-1); got != want {
				t.Fatalf("len(plans)=%d, want %d", got, want)
			}

			// Each week has n/2 matches; max week is 2*(n-1).
			weekCount := map[int]int{}
			weekTeams := map[int]map[int64]bool{}
			pairCounts := map[[2]int64]int{} // ordered pair (home, away)
			for _, p := range plans {
				weekCount[p.Week]++
				if weekTeams[p.Week] == nil {
					weekTeams[p.Week] = map[int64]bool{}
				}
				if weekTeams[p.Week][p.HomeID] {
					t.Fatalf("team %d appears twice in week %d (home)", p.HomeID, p.Week)
				}
				if weekTeams[p.Week][p.AwayID] {
					t.Fatalf("team %d appears twice in week %d (away)", p.AwayID, p.Week)
				}
				weekTeams[p.Week][p.HomeID] = true
				weekTeams[p.Week][p.AwayID] = true
				pairCounts[[2]int64{p.HomeID, p.AwayID}]++
			}

			expectedWeeks := 2 * (n - 1)
			if len(weekCount) != expectedWeeks {
				t.Fatalf("got %d distinct weeks, want %d", len(weekCount), expectedWeeks)
			}
			for w, c := range weekCount {
				if c != n/2 {
					t.Errorf("week %d has %d matches, want %d", w, c, n/2)
				}
			}

			// Each ordered (home, away) pair appears exactly once.
			if got, want := len(pairCounts), n*(n-1); got != want {
				t.Fatalf("distinct ordered pairs=%d, want %d", got, want)
			}
			for pair, c := range pairCounts {
				if c != 1 {
					t.Errorf("pair %v appears %d times, want 1", pair, c)
				}
				if pair[0] == pair[1] {
					t.Errorf("pair %v is self-match", pair)
				}
			}
		})
	}
}

func TestRoundRobinDoubleRound(t *testing.T) {
	t.Parallel()
	r := New()
	plans := r.Generate(mkTeams(4))

	// Each unordered pair {a, b} should appear exactly twice (once each direction).
	unordered := map[[2]int64]int{}
	for _, p := range plans {
		a, b := p.HomeID, p.AwayID
		if a > b {
			a, b = b, a
		}
		unordered[[2]int64{a, b}]++
	}
	for k, v := range unordered {
		if v != 2 {
			t.Errorf("unordered pair %v appeared %d times, want 2", k, v)
		}
	}
}
