package domain

import (
	"context"
	"time"
)

// MatchPredictor decides the outcome of a single match. It may be
// deterministic (a strength formula) or stochastic (Poisson goals, Elo
// with noise, an ML model).
//
// Implementations must be safe for concurrent use: a
// ChampionshipPredictor may call PredictMatch from many goroutines.
// Stochastic ones should take their seed in the constructor, not via
// context, so tests can pin it. A non-nil error aborts the surrounding
// simulation and is for real failures (cancelled context, invalid
// teams), not ordinary results like a draw.
type MatchPredictor interface {
	PredictMatch(ctx context.Context, home, away Team) (MatchResult, error)
}

// ChampionshipPredictor estimates each team's chance of winning the
// league from the current season state. Safe for concurrent use.
//
// It must not mutate the input state or anything reachable from it
// (clone first if a simulation needs to). Every team in state.Teams
// appears exactly once in the result, probabilities sum to 1 within
// 1e-9, and the slice is sorted by probability descending, ties broken
// by TeamID ascending.
type ChampionshipPredictor interface {
	PredictChampionship(ctx context.Context, state SeasonState) (ChampionshipForecast, error)
}

// Scheduler builds the fixture list for a set of teams, knowing nothing
// about seasons or DB IDs. The default is a double round robin via the
// circle method, which needs an even count of at least 2; the caller
// enforces that (in production the seasons.num_teams CHECK does).
type Scheduler interface {
	Generate(teams []Team) []FixturePlan
}

// Scorer turns a result into points per side: (3, 0) for a win and
// (1, 1) for a draw under Premier League rules. Only pass results from
// played matches, since a zero-value MatchResult reads as a real 0-0
// draw and scores (1, 1).
type Scorer interface {
	Points(r MatchResult) (home, away int)
}

// TableSorter orders rows in place by the league's tiebreaker rules
// (for the PL: points, goal difference, goals for, head-to-head). The
// played slice feeds the head-to-head step and must not be mutated.
type TableSorter interface {
	Sort(rows []TableRow, played []Match)
}

// TeamRepository persists Team records.
type TeamRepository interface {
	List(ctx context.Context) ([]Team, error)
	// ListBySeason returns a season's teams in one query, no N+1 on Get.
	ListBySeason(ctx context.Context, seasonID int64) ([]Team, error)
	Get(ctx context.Context, id int64) (Team, error)
}

// SeasonRepository persists Season records.
type SeasonRepository interface {
	Create(ctx context.Context, name string, teamIDs []int64) (Season, error)
	// CreateWithFixtures inserts the season, its team memberships, and
	// its fixtures in one transaction, so we never end up with a season
	// that has no fixtures and can never be played. CreateSeason uses
	// this; plain Create stays for tests and the no-fixtures case.
	CreateWithFixtures(ctx context.Context, name string, teamIDs []int64, fixtures []FixturePlan) (Season, error)
	Get(ctx context.Context, id int64) (Season, error)
	// List returns every season, newest first.
	List(ctx context.Context) ([]Season, error)
}

// MatchRepository persists Match records.
type MatchRepository interface {
	Get(ctx context.Context, matchID int64) (Match, error)
	ListBySeason(ctx context.Context, seasonID int64) ([]Match, error)
	ListByWeek(ctx context.Context, seasonID int64, week int) ([]Match, error)
	InsertFixtures(ctx context.Context, seasonID int64, plans []FixturePlan) error
	// RecordResult scores a match that hasn't been played and marks it
	// played. Returns ErrAlreadyPlayed if it already was.
	RecordResult(ctx context.Context, matchID int64, score Score, at time.Time) error
	// OverwriteResult corrects the score of a played match, keeping the
	// original played_at so order-sensitive consumers (Elo replays in
	// chronological order) stay consistent. Returns ErrNotPlayed if the
	// match hasn't been played yet.
	OverwriteResult(ctx context.Context, matchID int64, score Score) error
	// DeleteResults clears every result for the season but keeps the
	// fixtures, so the season can be replayed without recreating it.
	DeleteResults(ctx context.Context, seasonID int64) error
}

// ForecastSnapshotRepository persists the per-week forecasts the UI
// shows in its "Week N predictions" panel.
type ForecastSnapshotRepository interface {
	Save(ctx context.Context, seasonID int64, week int, f ChampionshipForecast) error
	Get(ctx context.Context, seasonID int64, week int) (ChampionshipForecast, error)
	// ListBySeason returns snapshots ordered by week ascending.
	ListBySeason(ctx context.Context, seasonID int64) ([]WeekSnapshot, error)
	DeleteBySeason(ctx context.Context, seasonID int64) error
}
