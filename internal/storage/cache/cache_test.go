package cache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// fakeTeams is a counting TeamRepository. Calls to List can be made to
// block on release so the singleflight behaviour is observable.
type fakeTeams struct {
	mu        sync.Mutex
	listCalls int
	seasonHit map[int64]int
	getHit    map[int64]int
	teams     []domain.Team
	release   chan struct{}
}

func newFakeTeams(teams ...domain.Team) *fakeTeams {
	return &fakeTeams{teams: teams, seasonHit: map[int64]int{}, getHit: map[int64]int{}}
}

func (f *fakeTeams) List(context.Context) ([]domain.Team, error) {
	f.mu.Lock()
	f.listCalls++
	f.mu.Unlock()
	if f.release != nil {
		<-f.release
	}
	return append([]domain.Team(nil), f.teams...), nil
}

func (f *fakeTeams) ListBySeason(_ context.Context, seasonID int64) ([]domain.Team, error) {
	f.mu.Lock()
	f.seasonHit[seasonID]++
	f.mu.Unlock()
	return append([]domain.Team(nil), f.teams...), nil
}

func (f *fakeTeams) Get(_ context.Context, id int64) (domain.Team, error) {
	f.mu.Lock()
	f.getHit[id]++
	f.mu.Unlock()
	for _, t := range f.teams {
		if t.ID == id {
			return t, nil
		}
	}
	return domain.Team{}, domain.ErrNotFound
}

func TestTeamsListCachesAndCopies(t *testing.T) {
	inner := newFakeTeams(domain.Team{ID: 1, Name: "A"}, domain.Team{ID: 2, Name: "B"})
	c := NewTeams(inner)
	ctx := context.Background()

	first, err := c.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if _, err := c.List(ctx); err != nil {
		t.Fatalf("list: %v", err)
	}
	if inner.listCalls != 1 {
		t.Errorf("inner List called %d times, want 1 (cached)", inner.listCalls)
	}

	// Mutating the returned slice must not corrupt the cached copy.
	first[0].Name = "MUTATED"
	again, _ := c.List(ctx)
	if again[0].Name != "A" {
		t.Errorf("cache was mutated through returned slice: got %q", again[0].Name)
	}
}

func TestTeamsListSingleflight(t *testing.T) {
	inner := newFakeTeams(domain.Team{ID: 1, Name: "A"})
	inner.release = make(chan struct{})
	c := NewTeams(inner)

	const n = 20
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			_, _ = c.List(context.Background())
		}()
	}
	// Let the goroutines pile up on the in-flight call, then release it.
	time.Sleep(50 * time.Millisecond)
	close(inner.release)
	wg.Wait()

	if inner.listCalls != 1 {
		t.Errorf("inner List called %d times, want 1 (singleflight)", inner.listCalls)
	}
}

func TestTeamsListBySeasonAndGetCache(t *testing.T) {
	inner := newFakeTeams(domain.Team{ID: 1, Name: "A"}, domain.Team{ID: 2, Name: "B"})
	c := NewTeams(inner)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if _, err := c.ListBySeason(ctx, 7); err != nil {
			t.Fatalf("by season: %v", err)
		}
	}
	if inner.seasonHit[7] != 1 {
		t.Errorf("ListBySeason hit inner %d times, want 1", inner.seasonHit[7])
	}

	// ListBySeason warms the per-ID cache, so Get is free afterwards.
	if _, err := c.Get(ctx, 1); err != nil {
		t.Fatalf("get: %v", err)
	}
	if inner.getHit[1] != 0 {
		t.Errorf("Get hit inner %d times, want 0 (warmed by ListBySeason)", inner.getHit[1])
	}

	if _, err := c.Get(ctx, 99); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("missing team: want ErrNotFound, got %v", err)
	}
}

// fakeSeasons is a counting SeasonRepository.
type fakeSeasons struct {
	mu        sync.Mutex
	getCalls  int
	listCalls int
	byID      map[int64]domain.Season
}

func newFakeSeasons(seasons ...domain.Season) *fakeSeasons {
	m := map[int64]domain.Season{}
	for _, s := range seasons {
		m[s.ID] = s
	}
	return &fakeSeasons{byID: m}
}

func (f *fakeSeasons) Create(_ context.Context, name string, teamIDs []int64) (domain.Season, error) {
	s := domain.Season{ID: int64(len(f.byID) + 1), Name: name, NumTeams: len(teamIDs)}
	f.byID[s.ID] = s
	return s, nil
}

func (f *fakeSeasons) CreateWithFixtures(ctx context.Context, name string, teamIDs []int64, _ []domain.FixturePlan) (domain.Season, error) {
	return f.Create(ctx, name, teamIDs)
}

func (f *fakeSeasons) Get(_ context.Context, id int64) (domain.Season, error) {
	f.mu.Lock()
	f.getCalls++
	f.mu.Unlock()
	s, ok := f.byID[id]
	if !ok {
		return domain.Season{}, domain.ErrNotFound
	}
	return s, nil
}

func (f *fakeSeasons) List(context.Context) ([]domain.Season, error) {
	f.mu.Lock()
	f.listCalls++
	f.mu.Unlock()
	out := make([]domain.Season, 0, len(f.byID))
	for _, s := range f.byID {
		out = append(out, s)
	}
	return out, nil
}

func TestSeasonsGetCaches(t *testing.T) {
	inner := newFakeSeasons(domain.Season{ID: 1, Name: "S1", NumTeams: 4})
	c := NewSeasons(inner)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		if _, err := c.Get(ctx, 1); err != nil {
			t.Fatalf("get: %v", err)
		}
	}
	if inner.getCalls != 1 {
		t.Errorf("inner Get called %d times, want 1 (cached)", inner.getCalls)
	}
}

func TestSeasonsListBypassesButWarms(t *testing.T) {
	inner := newFakeSeasons(domain.Season{ID: 1, Name: "S1", NumTeams: 4})
	c := NewSeasons(inner)
	ctx := context.Background()

	// List never caches: new seasons can appear, so it always hits inner.
	if _, err := c.List(ctx); err != nil {
		t.Fatalf("list: %v", err)
	}
	if _, err := c.List(ctx); err != nil {
		t.Fatalf("list: %v", err)
	}
	if inner.listCalls != 2 {
		t.Errorf("inner List called %d times, want 2 (no caching)", inner.listCalls)
	}
	// But it warms the per-ID cache, so a follow-up Get is free.
	if _, err := c.Get(ctx, 1); err != nil {
		t.Fatalf("get: %v", err)
	}
	if inner.getCalls != 0 {
		t.Errorf("Get hit inner %d times, want 0 (warmed by List)", inner.getCalls)
	}
}

func TestSeasonsCreateSeedsCache(t *testing.T) {
	inner := newFakeSeasons()
	c := NewSeasons(inner)
	ctx := context.Background()

	s, err := c.CreateWithFixtures(ctx, "New", []int64{1, 2}, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := c.Get(ctx, s.ID); err != nil {
		t.Fatalf("get: %v", err)
	}
	if inner.getCalls != 0 {
		t.Errorf("Get hit inner %d times, want 0 (seeded by create)", inner.getCalls)
	}
}
