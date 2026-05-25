// Package scheduler builds fixture lists for a season.
package scheduler

import "github.com/mehmetborasarioglu/insider-case-study/internal/domain"

// RoundRobin builds a double round robin with the classic circle
// method. Needs an even team count of at least 2, else returns nil.
type RoundRobin struct{}

// New returns a RoundRobin scheduler.
func New() *RoundRobin { return &RoundRobin{} }

// Generate produces the fixtures. Round 1 fills weeks 1..n-1; round 2
// mirrors it with home and away swapped in the back half of the season.
// The fixed team alternates home and away each round to keep its
// schedule balanced.
func (RoundRobin) Generate(teams []domain.Team) []domain.FixturePlan {
	n := len(teams)
	if n%2 != 0 || n < 2 {
		return nil
	}
	half := n / 2
	rounds := n - 1

	// arr holds the indexes of the rotating teams (everyone except teams[0]).
	arr := make([]int, n-1)
	for i := range arr {
		arr[i] = i + 1
	}

	plans := make([]domain.FixturePlan, 0, n*(n-1))

	for r := 0; r < rounds; r++ {
		week := r + 1

		// Pair involving fixed teams[0]. Alternate home and away
		// across rounds to even out their schedule.
		h, a := 0, arr[0]
		if r%2 == 1 {
			h, a = arr[0], 0
		}
		plans = append(plans, domain.FixturePlan{
			Week:   week,
			HomeID: teams[h].ID,
			AwayID: teams[a].ID,
		})

		// Remaining n/2 minus 1 pairs from the rotating ring.
		for i := 1; i < half; i++ {
			plans = append(plans, domain.FixturePlan{
				Week:   week,
				HomeID: teams[arr[i]].ID,
				AwayID: teams[arr[n-1-i]].ID,
			})
		}

		// Rotate arr right by 1.
		if n > 2 {
			last := arr[n-2]
			copy(arr[1:], arr[:n-2])
			arr[0] = last
		}
	}

	// Round 2: mirror round 1 with home and away swapped, weeks shifted.
	base := len(plans)
	for i := 0; i < base; i++ {
		p := plans[i]
		plans = append(plans, domain.FixturePlan{
			Week:   p.Week + rounds,
			HomeID: p.AwayID,
			AwayID: p.HomeID,
		})
	}

	return plans
}

var _ domain.Scheduler = (*RoundRobin)(nil)
