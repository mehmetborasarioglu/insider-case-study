// Package domain holds the core types and interfaces for the league
// simulator. It depends only on the standard library so every other
// package can import it safely.
package domain

import "time"

// Strength is a team's intrinsic rating. What the number means is up to
// the MatchPredictor. The Postgres CHECK keeps it in 1..100.
type Strength int

// Team is a participant in the league.
type Team struct {
	ID       int64
	Name     string
	Strength Strength
}

// Score is a final score line.
type Score struct {
	Home int
	Away int
}

// Season is a single run of the league.
type Season struct {
	ID        int64
	Name      string
	NumTeams  int
	CreatedAt time.Time
}

// TotalWeeks reports the number of matchweeks in a double round robin.
// For n=4 the answer is 6.
func (s Season) TotalWeeks() int { return 2 * (s.NumTeams - 1) }

// TotalMatches reports the total number of matches in a double round robin.
// For n=4 the answer is 12.
func (s Season) TotalMatches() int { return s.NumTeams * (s.NumTeams - 1) }

// Fixture is a scheduled match. ID is filled in by the storage layer
// after the row is persisted.
type Fixture struct {
	ID       int64
	SeasonID int64
	Week     int
	HomeID   int64
	AwayID   int64
}

// FixturePlan is what the Scheduler hands back: a draft fixture with no
// database identity yet. The service wraps these with the new season ID
// before they hit Postgres.
type FixturePlan struct {
	Week   int
	HomeID int64
	AwayID int64
}

// Match is a Fixture that may or may not have been played. Fixture is a
// named field, not embedded, so its fields don't get promoted onto
// Match. Score and PlayedAt mean something only when Played is true;
// the storage adapter handles the NULL conversion.
type Match struct {
	Fixture  Fixture
	Played   bool
	Score    Score
	PlayedAt time.Time
}

// MatchResult is what a MatchPredictor returns. Separate from Match so
// the predictor never sees fixture IDs or DB identity.
type MatchResult struct {
	Score Score
}

// TableRow is one row of the standings. GoalDiff is a method, not a
// field, so it can't drift from GoalsFor minus GoalsAgainst.
type TableRow struct {
	Team         Team
	Played       int
	Wins         int
	Draws        int
	Losses       int
	GoalsFor     int
	GoalsAgainst int
	Points       int
}

// GoalDiff returns GoalsFor minus GoalsAgainst.
func (r TableRow) GoalDiff() int { return r.GoalsFor - r.GoalsAgainst }

// Probability is a value in [0, 1].
type Probability float64

// ForecastEntry is one row of a championship forecast.
type ForecastEntry struct {
	TeamID      int64
	Probability Probability
}

// ChampionshipForecast lists teams by probability descending, ties
// broken by TeamID ascending. A slice, not a map, so iteration order
// stays stable for JSON and the UI.
type ChampionshipForecast []ForecastEntry

// WeekSnapshot pairs a week with the forecast captured when it was played.
type WeekSnapshot struct {
	Week     int
	Forecast ChampionshipForecast
}

// SeasonState is everything a ChampionshipPredictor needs in one
// envelope. Treat it as read-only; clone any slice you mean to mutate.
// CurrentWeek is 1-indexed and points at the next week to play, or
// TotalWeeks+1 once the season is done (IsComplete hides that detail).
type SeasonState struct {
	SeasonID    int64
	Teams       []Team
	Played      []Match
	Remaining   []Fixture
	Standings   []TableRow
	CurrentWeek int
	TotalWeeks  int
}

// IsComplete reports whether every match in the season has been played.
func (s SeasonState) IsComplete() bool { return s.CurrentWeek > s.TotalWeeks }
