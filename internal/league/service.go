package league

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// loadSeasonState fetches season, matches, and teams in parallel, so
// the three queries cost about one round trip instead of three.
func (s *Service) loadSeasonState(ctx context.Context, seasonID int64) (domain.Season, []domain.Match, []domain.Team, error) {
	var (
		season  domain.Season
		matches []domain.Match
		teams   []domain.Team
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		v, err := s.seasons.Get(gctx, seasonID)
		season = v
		return err
	})
	g.Go(func() error {
		v, err := s.matches.ListBySeason(gctx, seasonID)
		matches = v
		return err
	})
	g.Go(func() error {
		v, err := s.teams.ListBySeason(gctx, seasonID)
		teams = v
		return err
	})
	return season, matches, teams, g.Wait()
}

// Deps bundles the Service's dependencies. Eleven positional arguments
// would be unreadable, so New takes this struct instead.
type Deps struct {
	Teams     domain.TeamRepository
	Matches   domain.MatchRepository
	Seasons   domain.SeasonRepository
	Snapshots domain.ForecastSnapshotRepository
	Scheduler domain.Scheduler
	Predictor domain.MatchPredictor
	Champion  domain.ChampionshipPredictor
	Scorer    domain.Scorer
	Sorter    domain.TableSorter
	Clock     func() time.Time // injected so tests can pin time
	Logger    *slog.Logger
}

// Service orchestrates the league use cases. A per-season mutex
// serializes PlayWeek, PlayAll, EditMatch and ResetSeason against each
// other. In-memory locking suffices because we deploy a single
// instance; a multi-pod deploy would key pg_advisory_xact_lock by the
// season ID instead.
type Service struct {
	teams     domain.TeamRepository
	matches   domain.MatchRepository
	seasons   domain.SeasonRepository
	snapshots domain.ForecastSnapshotRepository
	scheduler domain.Scheduler
	predictor domain.MatchPredictor
	champion  domain.ChampionshipPredictor
	scorer    domain.Scorer
	sorter    domain.TableSorter
	clock     func() time.Time
	logger    *slog.Logger

	mu    sync.Mutex
	locks map[int64]*seasonMutex
}

// seasonMutex is a per-season lock plus a count of who holds or waits
// on it, so the Service can drop the map entry once it goes idle.
type seasonMutex struct {
	mu   sync.Mutex
	refs int
}

// New constructs a Service, panicking on a missing required dep. A nil
// dep is a wiring bug in main.go, so failing at startup beats a nil
// panic on the first request. Clock and Logger default if unset.
func New(d Deps) *Service {
	requireNonNil("Teams", d.Teams)
	requireNonNil("Matches", d.Matches)
	requireNonNil("Seasons", d.Seasons)
	requireNonNil("Snapshots", d.Snapshots)
	requireNonNil("Scheduler", d.Scheduler)
	requireNonNil("Predictor", d.Predictor)
	requireNonNil("Champion", d.Champion)
	requireNonNil("Scorer", d.Scorer)
	requireNonNil("Sorter", d.Sorter)
	if d.Clock == nil {
		d.Clock = time.Now
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Service{
		teams:     d.Teams,
		matches:   d.Matches,
		seasons:   d.Seasons,
		snapshots: d.Snapshots,
		scheduler: d.Scheduler,
		predictor: d.Predictor,
		champion:  d.Champion,
		scorer:    d.Scorer,
		sorter:    d.Sorter,
		clock:     d.Clock,
		logger:    d.Logger,
		locks:     make(map[int64]*seasonMutex),
	}
}

// requireNonNil panics when v is a nil interface or wraps a nil
// pointer. The second case is the classic Go trap: an interface can be
// non-nil while holding a nil concrete pointer, so v == nil isn't enough.
func requireNonNil(name string, v any) {
	if v == nil {
		panic("league.New: " + name + " is required")
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		if rv.IsNil() {
			panic("league.New: " + name + " is required")
		}
	}
}

// lockSeason takes the per-season lock, creating it on first use and
// counting this caller so the entry survives while anyone needs it.
// Pair every call with unlockSeason.
func (s *Service) lockSeason(seasonID int64) *seasonMutex {
	s.mu.Lock()
	sm := s.locks[seasonID]
	if sm == nil {
		sm = &seasonMutex{}
		s.locks[seasonID] = sm
	}
	sm.refs++
	s.mu.Unlock()

	sm.mu.Lock()
	return sm
}

// unlockSeason releases the lock and drops the map entry once no one
// else holds or waits on it, keeping the map from growing forever.
func (s *Service) unlockSeason(seasonID int64, sm *seasonMutex) {
	sm.mu.Unlock()

	s.mu.Lock()
	sm.refs--
	if sm.refs == 0 && s.locks[seasonID] == sm {
		delete(s.locks, seasonID)
	}
	s.mu.Unlock()
}

// Maximum teams per season. Way above realistic league sizes but low
// enough to keep the request body bounded and the round robin tractable.
const maxTeamsPerSeason = 32

// CreateSeason validates input, generates fixtures, and persists.
//
// Validation rules (every failure returns a *domain.FieldError so the
// HTTP layer can name the offending field in its 400 response):
//   - name must be non-empty
//   - team_ids must be even and contain at least 2 entries
//   - team_ids must contain at most maxTeamsPerSeason entries
//   - each team id must be positive and unique
//   - each team id must resolve to a known team
func (s *Service) CreateSeason(ctx context.Context, name string, teamIDs []int64) (domain.Season, error) {
	if name == "" {
		return domain.Season{}, domain.Invalid("name", "must not be empty")
	}
	if len(teamIDs) < 2 || len(teamIDs)%2 != 0 {
		return domain.Season{}, domain.Invalid("team_ids",
			fmt.Sprintf("must be even and at least 2, got %d", len(teamIDs)))
	}
	if len(teamIDs) > maxTeamsPerSeason {
		return domain.Season{}, domain.Invalid("team_ids",
			fmt.Sprintf("must contain at most %d entries, got %d", maxTeamsPerSeason, len(teamIDs)))
	}
	// Reject zero, negative and duplicate IDs at the trust boundary so we
	// don't surface cryptic FK violations from Postgres.
	seen := make(map[int64]bool, len(teamIDs))
	for _, id := range teamIDs {
		if id <= 0 {
			return domain.Season{}, domain.Invalid("team_ids",
				fmt.Sprintf("id %d must be positive", id))
		}
		if seen[id] {
			return domain.Season{}, domain.Invalid("team_ids",
				fmt.Sprintf("id %d is duplicated", id))
		}
		seen[id] = true
	}
	// Resolve every team so we fail fast if any ID is unknown.
	teams := make([]domain.Team, 0, len(teamIDs))
	for _, id := range teamIDs {
		t, err := s.teams.Get(ctx, id)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Season{}, fmt.Errorf("team %d: %w", id, domain.ErrNotFound)
			}
			return domain.Season{}, fmt.Errorf("season: load team %d: %w", id, err)
		}
		teams = append(teams, t)
	}
	plans := s.scheduler.Generate(teams)
	if plans == nil {
		return domain.Season{}, domain.Invalid("team_ids", "scheduler could not build fixtures")
	}
	// Single transaction: a partial failure must not leave behind a
	// season with no fixtures (unplayable forever).
	season, err := s.seasons.CreateWithFixtures(ctx, name, teamIDs, plans)
	if err != nil {
		return domain.Season{}, fmt.Errorf("season: persist: %w", err)
	}
	s.logger.InfoContext(ctx, "season created",
		"season_id", season.ID,
		"name", season.Name,
		"num_teams", season.NumTeams,
	)
	return season, nil
}

// ListSeasons returns every season ordered newest first.
func (s *Service) ListSeasons(ctx context.Context) ([]domain.Season, error) {
	return s.seasons.List(ctx)
}

// WeekMatches returns the fixtures (played or not) for a single week.
func (s *Service) WeekMatches(ctx context.Context, seasonID int64, week int) ([]domain.Match, error) {
	return s.matches.ListByWeek(ctx, seasonID, week)
}

// AllMatches returns every fixture for the season in one round trip.
// Used by the listing endpoint to avoid a per week N+1 fanout.
func (s *Service) AllMatches(ctx context.Context, seasonID int64) ([]domain.Match, error) {
	return s.matches.ListBySeason(ctx, seasonID)
}

// CurrentWeek returns the next week still to be played, or TotalWeeks+1
// once the season is finished.
func (s *Service) CurrentWeek(ctx context.Context, seasonID int64) (int, error) {
	season, err := s.seasons.Get(ctx, seasonID)
	if err != nil {
		return 0, err
	}
	all, err := s.matches.ListBySeason(ctx, seasonID)
	if err != nil {
		return 0, err
	}
	return currentWeekOf(all, season), nil
}

// lastPlayedWeek returns the highest week with a played match, or 0 if
// none have been played.
func lastPlayedWeek(all []domain.Match) int {
	last := 0
	for _, m := range all {
		if m.Played && m.Fixture.Week > last {
			last = m.Fixture.Week
		}
	}
	return last
}

// currentWeekOf reports the next week to play: one past the last week
// with results. The service always plays a full week at a time, so this
// holds without scanning for partial weeks. Caps at TotalWeeks+1 when
// every week is done.
func currentWeekOf(all []domain.Match, season domain.Season) int {
	if week := lastPlayedWeek(all) + 1; week <= season.TotalWeeks() {
		return week
	}
	return season.TotalWeeks() + 1
}

// CurrentTable returns the live standings.
func (s *Service) CurrentTable(ctx context.Context, seasonID int64) ([]domain.TableRow, error) {
	matches, err := s.matches.ListBySeason(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	teams, err := s.teams.ListBySeason(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	return computeStandings(matches, teams, s.scorer, s.sorter), nil
}

// PlayWeek plays the next unfinished week's fixtures via the
// MatchPredictor and persists a snapshot of the resulting forecast.
func (s *Service) PlayWeek(ctx context.Context, seasonID int64) (int, []domain.Match, error) {
	sm := s.lockSeason(seasonID)
	defer s.unlockSeason(seasonID, sm)
	return s.playNextWeekLocked(ctx, seasonID)
}

// PlayAll runs PlayWeek until the season is complete.
func (s *Service) PlayAll(ctx context.Context, seasonID int64) ([]domain.Match, error) {
	sm := s.lockSeason(seasonID)
	defer s.unlockSeason(seasonID, sm)

	var played []domain.Match
	for {
		_, weekPlayed, err := s.playNextWeekLocked(ctx, seasonID)
		if err != nil {
			if errors.Is(err, domain.ErrSeasonComplete) {
				return played, nil
			}
			return played, err
		}
		played = append(played, weekPlayed...)
	}
}

// playNextWeekLocked plays the next week's unfinished fixtures, records
// each result, then computes and saves the forecast snapshot. The
// caller holds the per-season lock.
//
// On a mid-week failure the already-recorded matches stay committed and
// a retry is safe, since the loop skips matches already played. If the
// snapshot Save fails after the matches commit, the week is played but
// its snapshot is missing; the next EditMatch on that week or a later
// one rewrites the gap via reSnapshotFrom. That's a better trade than
// wrapping the whole thing in one transaction.
func (s *Service) playNextWeekLocked(ctx context.Context, seasonID int64) (int, []domain.Match, error) {
	season, all, teams, err := s.loadSeasonState(ctx, seasonID)
	if err != nil {
		return 0, nil, err
	}

	// Pick the smallest week that still has any unplayed fixture.
	nextWeek := 0
	for _, m := range all {
		if !m.Played && (nextWeek == 0 || m.Fixture.Week < nextWeek) {
			nextWeek = m.Fixture.Week
		}
	}
	if nextWeek == 0 {
		return 0, nil, domain.ErrSeasonComplete
	}

	teamByID := make(map[int64]domain.Team, len(teams))
	for _, t := range teams {
		teamByID[t.ID] = t
	}

	now := s.clock()
	var weekPlayed []domain.Match
	for i := range all {
		m := &all[i]
		if m.Fixture.Week != nextWeek || m.Played {
			continue
		}
		res, err := s.predictor.PredictMatch(ctx, teamByID[m.Fixture.HomeID], teamByID[m.Fixture.AwayID])
		if err != nil {
			return 0, nil, fmt.Errorf("predict match %d: %w", m.Fixture.ID, err)
		}
		if err := s.matches.RecordResult(ctx, m.Fixture.ID, res.Score, now); err != nil {
			return 0, nil, fmt.Errorf("record match %d: %w", m.Fixture.ID, err)
		}
		// Mirror the freshly played state into the in memory copy so the
		// snapshot below works without a second fetch.
		m.Played = true
		m.Score = res.Score
		m.PlayedAt = now
		weekPlayed = append(weekPlayed, *m)
	}

	// Compute the end of week forecast from the data we already have.
	state := buildStateAsOfWith(season, teams, all, nextWeek, s.scorer, s.sorter)
	forecast, err := s.champion.PredictChampionship(ctx, state)
	if err != nil {
		return 0, nil, fmt.Errorf("forecast: %w", err)
	}
	if err := s.snapshots.Save(ctx, seasonID, nextWeek, forecast); err != nil {
		return 0, nil, fmt.Errorf("save snapshot: %w", err)
	}
	s.logger.InfoContext(ctx, "week played",
		"season_id", seasonID,
		"week", nextWeek,
		"matches", len(weekPlayed),
	)
	return nextWeek, weekPlayed, nil
}

// EditMatch overwrites a played match's score, then rewrites every
// snapshot from the edited week onward so the championship forecasts
// reflect the new history.
func (s *Service) EditMatch(ctx context.Context, seasonID, matchID int64, newScore domain.Score) error {
	sm := s.lockSeason(seasonID)
	defer s.unlockSeason(seasonID, sm)

	m, err := s.matches.Get(ctx, matchID)
	if err != nil {
		return err
	}
	if m.Fixture.SeasonID != seasonID {
		return fmt.Errorf("match %d does not belong to season %d: %w", matchID, seasonID, domain.ErrNotFound)
	}
	if !m.Played {
		return fmt.Errorf("match %d: %w", matchID, domain.ErrNotPlayed)
	}
	if err := s.matches.OverwriteResult(ctx, matchID, newScore); err != nil {
		return err
	}
	if err := s.reSnapshotFrom(ctx, seasonID, m.Fixture.Week); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "match edited",
		"season_id", seasonID,
		"match_id", matchID,
		"week", m.Fixture.Week,
		"home_goals", newScore.Home,
		"away_goals", newScore.Away,
	)
	return nil
}

// ResetSeason wipes all results and snapshots. Fixtures stay so the
// user can replay without recreating the season.
func (s *Service) ResetSeason(ctx context.Context, seasonID int64) error {
	sm := s.lockSeason(seasonID)
	defer s.unlockSeason(seasonID, sm)

	if err := s.matches.DeleteResults(ctx, seasonID); err != nil {
		return err
	}
	if err := s.snapshots.DeleteBySeason(ctx, seasonID); err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "season reset", "season_id", seasonID)
	return nil
}

// Forecast returns the live championship forecast when week is nil, or
// the stored snapshot for the given week otherwise.
func (s *Service) Forecast(ctx context.Context, seasonID int64, week *int) (domain.ChampionshipForecast, error) {
	if week != nil {
		return s.snapshots.Get(ctx, seasonID, *week)
	}
	state, err := s.buildLiveState(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	return s.champion.PredictChampionship(ctx, state)
}

// buildLiveState assembles the SeasonState reflecting the current
// world: every played match counted, every unplayed fixture remaining.
func (s *Service) buildLiveState(ctx context.Context, seasonID int64) (domain.SeasonState, error) {
	season, all, teams, err := s.loadSeasonState(ctx, seasonID)
	if err != nil {
		return domain.SeasonState{}, err
	}
	return buildStateAsOfWith(season, teams, all, lastPlayedWeek(all), s.scorer, s.sorter), nil
}

// reSnapshotFrom rewrites the forecast snapshot for every week from
// fromWeek up to the last played week. Loads season, teams and matches
// once and reuses them so the round trip count stays flat regardless
// of how many weeks need redoing.
func (s *Service) reSnapshotFrom(ctx context.Context, seasonID int64, fromWeek int) error {
	season, all, teams, err := s.loadSeasonState(ctx, seasonID)
	if err != nil {
		return err
	}
	lastPlayed := lastPlayedWeek(all)
	for w := fromWeek; w <= lastPlayed; w++ {
		state := buildStateAsOfWith(season, teams, all, w, s.scorer, s.sorter)
		forecast, err := s.champion.PredictChampionship(ctx, state)
		if err != nil {
			return err
		}
		if err := s.snapshots.Save(ctx, seasonID, w, forecast); err != nil {
			return err
		}
	}
	return nil
}

// buildStateAsOfWith assembles a SeasonState as if only matches in
// weeks at or before week had been played. Pure function over pre
// loaded data so it does no I/O.
func buildStateAsOfWith(season domain.Season, teams []domain.Team, all []domain.Match, week int, scorer domain.Scorer, sorter domain.TableSorter) domain.SeasonState {
	var played []domain.Match
	var remaining []domain.Fixture
	for _, m := range all {
		switch {
		case m.Fixture.Week <= week && m.Played:
			played = append(played, m)
		case m.Fixture.Week > week:
			remaining = append(remaining, m.Fixture)
		}
	}
	standings := computeStandings(played, teams, scorer, sorter)
	currentWeek := week + 1
	totalWeeks := season.TotalWeeks()
	if currentWeek > totalWeeks {
		currentWeek = totalWeeks + 1
	}
	return domain.SeasonState{
		SeasonID:    season.ID,
		Teams:       teams,
		Played:      played,
		Remaining:   remaining,
		Standings:   standings,
		CurrentWeek: currentWeek,
		TotalWeeks:  totalWeeks,
	}
}
