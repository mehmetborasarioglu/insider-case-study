package league

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// -------------------------------------------------------------------- Teams

type fakeTeams struct {
	mu   sync.Mutex
	byID map[int64]domain.Team
}

func newFakeTeams(teams ...domain.Team) *fakeTeams {
	f := &fakeTeams{byID: map[int64]domain.Team{}}
	for _, t := range teams {
		f.byID[t.ID] = t
	}
	return f
}

func (f *fakeTeams) List(_ context.Context) ([]domain.Team, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.Team, 0, len(f.byID))
	for _, t := range f.byID {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (f *fakeTeams) Get(_ context.Context, id int64) (domain.Team, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.byID[id]
	if !ok {
		return domain.Team{}, fmt.Errorf("team %d: %w", id, domain.ErrNotFound)
	}
	return t, nil
}

// ListBySeason in the fake returns every team (tests use all teams per season).
func (f *fakeTeams) ListBySeason(ctx context.Context, _ int64) ([]domain.Team, error) {
	return f.List(ctx)
}

// ------------------------------------------------------------------ Seasons

type fakeSeasons struct {
	mu      sync.Mutex
	next    int64
	byID    map[int64]domain.Season
	matches *fakeMatches // optional, used by CreateWithFixtures
}

// newFakeSeasons takes the fake match repo so CreateWithFixtures can
// mirror the production transactional behaviour (insert season +
// fixtures atomically). Pass nil if a particular test never calls
// CreateWithFixtures.
func newFakeSeasons(matches *fakeMatches) *fakeSeasons {
	return &fakeSeasons{byID: map[int64]domain.Season{}, matches: matches}
}

func (f *fakeSeasons) Create(_ context.Context, name string, teamIDs []int64) (domain.Season, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	s := domain.Season{
		ID:        f.next,
		Name:      name,
		NumTeams:  len(teamIDs),
		CreatedAt: time.Now(),
	}
	f.byID[s.ID] = s
	return s, nil
}

func (f *fakeSeasons) CreateWithFixtures(ctx context.Context, name string, teamIDs []int64, fixtures []domain.FixturePlan) (domain.Season, error) {
	s, err := f.Create(ctx, name, teamIDs)
	if err != nil {
		return domain.Season{}, err
	}
	if f.matches != nil {
		_ = f.matches.InsertFixtures(ctx, s.ID, fixtures)
	}
	return s, nil
}

func (f *fakeSeasons) Get(_ context.Context, id int64) (domain.Season, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.byID[id]
	if !ok {
		return domain.Season{}, fmt.Errorf("season %d: %w", id, domain.ErrNotFound)
	}
	return s, nil
}

func (f *fakeSeasons) List(_ context.Context) ([]domain.Season, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.Season, 0, len(f.byID))
	for _, s := range f.byID {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

// ------------------------------------------------------------------ Matches

type fakeMatches struct {
	mu   sync.Mutex
	next int64
	byID map[int64]domain.Match
}

func newFakeMatches() *fakeMatches {
	return &fakeMatches{byID: map[int64]domain.Match{}}
}

func (f *fakeMatches) Get(_ context.Context, id int64) (domain.Match, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.byID[id]
	if !ok {
		return domain.Match{}, fmt.Errorf("match %d: %w", id, domain.ErrNotFound)
	}
	return m, nil
}

func (f *fakeMatches) ListBySeason(_ context.Context, seasonID int64) ([]domain.Match, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.Match
	for _, m := range f.byID {
		if m.Fixture.SeasonID == seasonID {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Fixture.Week != out[j].Fixture.Week {
			return out[i].Fixture.Week < out[j].Fixture.Week
		}
		return out[i].Fixture.ID < out[j].Fixture.ID
	})
	return out, nil
}

func (f *fakeMatches) ListByWeek(_ context.Context, seasonID int64, week int) ([]domain.Match, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.Match
	for _, m := range f.byID {
		if m.Fixture.SeasonID == seasonID && m.Fixture.Week == week {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Fixture.ID < out[j].Fixture.ID })
	return out, nil
}

func (f *fakeMatches) InsertFixtures(_ context.Context, seasonID int64, plans []domain.FixturePlan) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range plans {
		f.next++
		f.byID[f.next] = domain.Match{
			Fixture: domain.Fixture{
				ID:       f.next,
				SeasonID: seasonID,
				Week:     p.Week,
				HomeID:   p.HomeID,
				AwayID:   p.AwayID,
			},
		}
	}
	return nil
}

func (f *fakeMatches) RecordResult(_ context.Context, id int64, score domain.Score, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.byID[id]
	if !ok {
		return fmt.Errorf("match %d: %w", id, domain.ErrNotFound)
	}
	if m.Played {
		return fmt.Errorf("match %d: %w", id, domain.ErrAlreadyPlayed)
	}
	m.Played = true
	m.Score = score
	m.PlayedAt = at
	f.byID[id] = m
	return nil
}

func (f *fakeMatches) OverwriteResult(_ context.Context, id int64, score domain.Score) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, ok := f.byID[id]
	if !ok {
		return fmt.Errorf("match %d: %w", id, domain.ErrNotFound)
	}
	if !m.Played {
		return fmt.Errorf("match %d: %w", id, domain.ErrNotPlayed)
	}
	m.Score = score
	// Note: PlayedAt deliberately preserved to maintain chronological order.
	f.byID[id] = m
	return nil
}

func (f *fakeMatches) DeleteResults(_ context.Context, seasonID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, m := range f.byID {
		if m.Fixture.SeasonID == seasonID {
			m.Played = false
			m.Score = domain.Score{}
			m.PlayedAt = time.Time{}
			f.byID[id] = m
		}
	}
	return nil
}

// ---------------------------------------------------------------- Snapshots

type snapKey struct {
	seasonID int64
	week     int
}

type fakeSnaps struct {
	mu        sync.Mutex
	byKey     map[snapKey]domain.ChampionshipForecast
	saveCount int // total Save calls across all seasons/weeks (test instrumentation)
}

func newFakeSnaps() *fakeSnaps {
	return &fakeSnaps{byKey: map[snapKey]domain.ChampionshipForecast{}}
}

func (f *fakeSnaps) Save(_ context.Context, seasonID int64, week int, fc domain.ChampionshipForecast) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byKey[snapKey{seasonID, week}] = append(domain.ChampionshipForecast(nil), fc...)
	f.saveCount++
	return nil
}

func (f *fakeSnaps) Get(_ context.Context, seasonID int64, week int) (domain.ChampionshipForecast, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fc, ok := f.byKey[snapKey{seasonID, week}]
	if !ok {
		return nil, fmt.Errorf("snapshot s=%d w=%d: %w", seasonID, week, domain.ErrNotFound)
	}
	return append(domain.ChampionshipForecast(nil), fc...), nil
}

func (f *fakeSnaps) ListBySeason(_ context.Context, seasonID int64) ([]domain.WeekSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.WeekSnapshot
	for k, v := range f.byKey {
		if k.seasonID == seasonID {
			out = append(out, domain.WeekSnapshot{Week: k.week, Forecast: append(domain.ChampionshipForecast(nil), v...)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Week < out[j].Week })
	return out, nil
}

func (f *fakeSnaps) DeleteBySeason(_ context.Context, seasonID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.byKey {
		if k.seasonID == seasonID {
			delete(f.byKey, k)
		}
	}
	return nil
}

// --------------------------------------------------------------- Predictors

// scriptedPredictor returns a fixed result for every match. Tracks call
// count to detect logic drift across tests.
type scriptedPredictor struct {
	mu     sync.Mutex
	calls  int
	result domain.MatchResult
}

func (p *scriptedPredictor) PredictMatch(_ context.Context, _, _ domain.Team) (domain.MatchResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.result, nil
}

// fakeChampion returns a constant forecast and counts calls. Used to verify
// re-snapshot behavior on EditMatch.
type fakeChampion struct {
	mu       sync.Mutex
	calls    int
	forecast domain.ChampionshipForecast
}

func (f *fakeChampion) PredictChampionship(_ context.Context, _ domain.SeasonState) (domain.ChampionshipForecast, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return append(domain.ChampionshipForecast(nil), f.forecast...), nil
}

// dynamicChampion returns a forecast derived from the input standings, so
// edits cause meaningful output changes. Used in distributional tests.
type dynamicChampion struct{}

func (dynamicChampion) PredictChampionship(_ context.Context, st domain.SeasonState) (domain.ChampionshipForecast, error) {
	// Probability proportional to (1 + points) so unplayed seasons still sum to 1.
	out := make(domain.ChampionshipForecast, 0, len(st.Teams))
	total := 0.0
	weights := map[int64]float64{}
	for _, t := range st.Teams {
		w := 1.0
		for _, r := range st.Standings {
			if r.Team.ID == t.ID {
				w = float64(1 + r.Points)
				break
			}
		}
		weights[t.ID] = w
		total += w
	}
	for _, t := range st.Teams {
		out = append(out, domain.ForecastEntry{
			TeamID:      t.ID,
			Probability: domain.Probability(weights[t.ID] / total),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Probability != out[j].Probability {
			return out[i].Probability > out[j].Probability
		}
		return out[i].TeamID < out[j].TeamID
	})
	return out, nil
}
