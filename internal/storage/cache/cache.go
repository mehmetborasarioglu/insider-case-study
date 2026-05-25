// Package cache wraps the storage repositories with in-memory caches.
// What it caches (team rosters, season metadata) never changes once
// created, so entries live for the whole process and an LRU would be
// overkill. A singleflight.Group collapses a burst of first-time
// callers into one repo call; an RWMutex guards the maps for the cheap
// reads afterwards.
package cache

import (
	"context"
	"strconv"
	"sync"

	"golang.org/x/sync/singleflight"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// Teams caches a TeamRepository. A season's teams never change once
// created, so entries live for the process lifetime.
type Teams struct {
	inner    domain.TeamRepository
	sf       singleflight.Group
	mu       sync.RWMutex
	all      []domain.Team           // result of List
	bySeason map[int64][]domain.Team // result of ListBySeason
	byID     map[int64]domain.Team   // result of Get
}

// NewTeams wraps the underlying repo.
func NewTeams(inner domain.TeamRepository) *Teams {
	return &Teams{
		inner:    inner,
		bySeason: make(map[int64][]domain.Team),
		byID:     make(map[int64]domain.Team),
	}
}

// List returns every team, hitting the repo once and collapsing
// concurrent cold-start callers via singleflight. The result is a
// defensive copy, so a caller that sorts or appends to it can't corrupt
// the cache for everyone else.
func (c *Teams) List(ctx context.Context) ([]domain.Team, error) {
	c.mu.RLock()
	if c.all != nil {
		out := append([]domain.Team(nil), c.all...)
		c.mu.RUnlock()
		return out, nil
	}
	c.mu.RUnlock()

	v, err, _ := c.sf.Do("all", func() (any, error) {
		return c.inner.List(ctx)
	})
	if err != nil {
		return nil, err
	}
	list := v.([]domain.Team)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.all = list
	for _, t := range list {
		c.byID[t.ID] = t
	}
	// Copy on the way out too: the slice we just stored is now the cache,
	// so handing it back raw would let the first caller mutate it.
	return append([]domain.Team(nil), list...), nil
}

// ListBySeason returns the teams in one season, cached per season ID.
// Returns a defensive copy; see List for the rationale.
func (c *Teams) ListBySeason(ctx context.Context, seasonID int64) ([]domain.Team, error) {
	c.mu.RLock()
	if v, ok := c.bySeason[seasonID]; ok {
		out := append([]domain.Team(nil), v...)
		c.mu.RUnlock()
		return out, nil
	}
	c.mu.RUnlock()

	key := "season:" + strconv.FormatInt(seasonID, 10)
	v, err, _ := c.sf.Do(key, func() (any, error) {
		return c.inner.ListBySeason(ctx, seasonID)
	})
	if err != nil {
		return nil, err
	}
	teams := v.([]domain.Team)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.bySeason[seasonID] = teams
	for _, t := range teams {
		c.byID[t.ID] = t
	}
	return append([]domain.Team(nil), teams...), nil
}

// Get returns a single team, satisfying it from the cache when possible.
func (c *Teams) Get(ctx context.Context, id int64) (domain.Team, error) {
	c.mu.RLock()
	if t, ok := c.byID[id]; ok {
		c.mu.RUnlock()
		return t, nil
	}
	c.mu.RUnlock()

	key := "team:" + strconv.FormatInt(id, 10)
	v, err, _ := c.sf.Do(key, func() (any, error) {
		return c.inner.Get(ctx, id)
	})
	if err != nil {
		return domain.Team{}, err
	}
	t := v.(domain.Team)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.byID[id] = t
	return t, nil
}

var _ domain.TeamRepository = (*Teams)(nil)

// Seasons wraps a SeasonRepository with an in memory cache. A season's
// metadata is immutable after Create; only its matches change.
type Seasons struct {
	inner domain.SeasonRepository
	sf    singleflight.Group
	mu    sync.RWMutex
	byID  map[int64]domain.Season
}

// NewSeasons wraps the underlying repo.
func NewSeasons(inner domain.SeasonRepository) *Seasons {
	return &Seasons{inner: inner, byID: make(map[int64]domain.Season)}
}

// Create proxies to the underlying repo and seeds the cache from the
// returned Season, so the next Get is free.
func (c *Seasons) Create(ctx context.Context, name string, teamIDs []int64) (domain.Season, error) {
	s, err := c.inner.Create(ctx, name, teamIDs)
	if err != nil {
		return domain.Season{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.byID[s.ID] = s
	return s, nil
}

// CreateWithFixtures proxies to the underlying repo's atomic
// season + fixtures insert and seeds the cache.
func (c *Seasons) CreateWithFixtures(
	ctx context.Context, name string, teamIDs []int64, fixtures []domain.FixturePlan,
) (domain.Season, error) {
	s, err := c.inner.CreateWithFixtures(ctx, name, teamIDs, fixtures)
	if err != nil {
		return domain.Season{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.byID[s.ID] = s
	return s, nil
}

// List bypasses the cache. New seasons can appear at any time, so we
// don't want a stale list. Individual lookups still hit the cache.
func (c *Seasons) List(ctx context.Context) ([]domain.Season, error) {
	list, err := c.inner.List(ctx)
	if err != nil {
		return nil, err
	}
	// Take the opportunity to warm the per ID cache.
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range list {
		c.byID[s.ID] = s
	}
	return list, nil
}

// Get returns a single season, satisfying it from the cache when
// possible. Concurrent first time callers are deduplicated via
// singleflight so a cold start does not stampede the database.
func (c *Seasons) Get(ctx context.Context, id int64) (domain.Season, error) {
	c.mu.RLock()
	if s, ok := c.byID[id]; ok {
		c.mu.RUnlock()
		return s, nil
	}
	c.mu.RUnlock()

	key := "season:" + strconv.FormatInt(id, 10)
	v, err, _ := c.sf.Do(key, func() (any, error) {
		return c.inner.Get(ctx, id)
	})
	if err != nil {
		return domain.Season{}, err
	}
	s := v.(domain.Season)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.byID[id] = s
	return s, nil
}

var _ domain.SeasonRepository = (*Seasons)(nil)
