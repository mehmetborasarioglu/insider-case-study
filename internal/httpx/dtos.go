package httpx

import (
	"time"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// DTOs are separate from the domain types so the wire format stays
// stable as the internal representation changes.

type teamDTO struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Strength int    `json:"strength"`
}

type seasonDTO struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	NumTeams    int       `json:"num_teams"`
	CreatedAt   time.Time `json:"created_at"`
	TotalWeeks  int       `json:"total_weeks"`
	CurrentWeek int       `json:"current_week"`
}

type matchDTO struct {
	ID        int64      `json:"id"`
	Week      int        `json:"week"`
	HomeID    int64      `json:"home_id"`
	AwayID    int64      `json:"away_id"`
	Played    bool       `json:"played"`
	HomeGoals *int       `json:"home_goals,omitempty"`
	AwayGoals *int       `json:"away_goals,omitempty"`
	PlayedAt  *time.Time `json:"played_at,omitempty"`
}

type tableRowDTO struct {
	TeamID       int64  `json:"team_id"`
	TeamName     string `json:"team_name"`
	Played       int    `json:"played"`
	Wins         int    `json:"wins"`
	Draws        int    `json:"draws"`
	Losses       int    `json:"losses"`
	GoalsFor     int    `json:"goals_for"`
	GoalsAgainst int    `json:"goals_against"`
	GoalDiff     int    `json:"goal_diff"`
	Points       int    `json:"points"`
}

type forecastEntryDTO struct {
	TeamID      int64   `json:"team_id"`
	TeamName    string  `json:"team_name"`
	Probability float64 `json:"probability"`
}

type forecastDTO struct {
	Week    *int               `json:"week,omitempty"`
	Entries []forecastEntryDTO `json:"entries"`
}

type snapshotDTO struct {
	Season   seasonDTO     `json:"season"`
	Week     int           `json:"week"`
	Table    []tableRowDTO `json:"table"`
	Matches  []matchDTO    `json:"matches"`
	Forecast forecastDTO   `json:"forecast"`
}

type editMatchRequest struct {
	HomeGoals int `json:"home_goals"`
	AwayGoals int `json:"away_goals"`
}

// Mappers from domain types to wire DTOs.

func toMatchDTO(m domain.Match) matchDTO {
	d := matchDTO{
		ID: m.Fixture.ID, Week: m.Fixture.Week,
		HomeID: m.Fixture.HomeID, AwayID: m.Fixture.AwayID,
		Played: m.Played,
	}
	if m.Played {
		h, a := m.Score.Home, m.Score.Away
		pa := m.PlayedAt
		d.HomeGoals = &h
		d.AwayGoals = &a
		d.PlayedAt = &pa
	}
	return d
}

func toMatchDTOs(ms []domain.Match) []matchDTO {
	out := make([]matchDTO, len(ms))
	for i, m := range ms {
		out[i] = toMatchDTO(m)
	}
	return out
}

func toTableRowDTOs(rows []domain.TableRow) []tableRowDTO {
	out := make([]tableRowDTO, len(rows))
	for i, r := range rows {
		out[i] = tableRowDTO{
			TeamID: r.Team.ID, TeamName: r.Team.Name,
			Played: r.Played, Wins: r.Wins, Draws: r.Draws, Losses: r.Losses,
			GoalsFor: r.GoalsFor, GoalsAgainst: r.GoalsAgainst,
			GoalDiff: r.GoalDiff(), Points: r.Points,
		}
	}
	return out
}

func toForecastDTO(week *int, fc domain.ChampionshipForecast, names map[int64]string) forecastDTO {
	out := forecastDTO{Week: week, Entries: make([]forecastEntryDTO, len(fc))}
	for i, e := range fc {
		out.Entries[i] = forecastEntryDTO{
			TeamID:      e.TeamID,
			TeamName:    names[e.TeamID],
			Probability: float64(e.Probability),
		}
	}
	return out
}
