package league

import (
	"context"
	"fmt"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// SeasonSnapshot is the all in one envelope the snapshot endpoint
// returns: season meta, table, matches for one week, and the forecast
// (either the stored snapshot or the live computation).
type SeasonSnapshot struct {
	Season   domain.Season
	Table    []domain.TableRow
	Week     int            // the week the Matches and Forecast describe
	Matches  []domain.Match // the matches scheduled for Week
	Forecast domain.ChampionshipForecast
	// CurrentWeek is the next unfinished week. When the season is
	// complete it equals TotalWeeks + 1.
	CurrentWeek int
	TotalWeeks  int
}

// SeasonSnapshot returns the whole view in one call so the UI doesn't
// fetch table, matches, and forecast separately. Pass nil for week to
// get the latest played week.
func (s *Service) SeasonSnapshot(ctx context.Context, seasonID int64, week *int) (SeasonSnapshot, error) {
	season, all, teams, err := s.loadSeasonState(ctx, seasonID)
	if err != nil {
		return SeasonSnapshot{}, err
	}

	lastPlayed := lastPlayedWeek(all)

	// chosenWeek is the week whose matches we display. Default to the
	// latest played week; 0 means pre-season.
	chosenWeek := lastPlayed
	if week != nil {
		chosenWeek = *week
	}

	// Standings and forecast describe the end of chosenWeek, clamped to
	// the latest week with results so a current or future view still
	// shows a real table instead of an empty one. Build that state once
	// and reuse it for both panels.
	asOfWeek := chosenWeek
	if asOfWeek > lastPlayed {
		asOfWeek = lastPlayed
	}
	asOf := buildStateAsOfWith(season, teams, all, asOfWeek, s.scorer, s.sorter)

	var weekMatches []domain.Match
	for _, m := range all {
		if m.Fixture.Week == chosenWeek {
			weekMatches = append(weekMatches, m)
		}
	}

	// Prefer the forecast snapshot saved when this past week was played
	// (by PlayWeek or reSnapshotFrom). Otherwise compute it from the same
	// as-of state the standings use, so the two panels always agree.
	var forecast domain.ChampionshipForecast
	if week != nil && *week <= lastPlayed {
		if fc, ferr := s.snapshots.Get(ctx, seasonID, *week); ferr == nil {
			forecast = fc
		}
	}
	if forecast == nil {
		fc, err := s.champion.PredictChampionship(ctx, asOf)
		if err != nil {
			return SeasonSnapshot{}, fmt.Errorf("forecast: %w", err)
		}
		forecast = fc
	}

	return SeasonSnapshot{
		Season:      season,
		Table:       asOf.Standings,
		Week:        chosenWeek,
		Matches:     weekMatches,
		Forecast:    forecast,
		CurrentWeek: currentWeekOf(all, season),
		TotalWeeks:  season.TotalWeeks(),
	}, nil
}
