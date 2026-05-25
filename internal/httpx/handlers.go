package httpx

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
	"github.com/mehmetborasarioglu/insider-case-study/internal/league"
)

// Register mounts every endpoint on mux. uiHandler is the embedded UI
// served from "/"; pass nil to skip it.
func Register(mux *http.ServeMux, svc *league.Service, teams domain.TeamRepository, seasons domain.SeasonRepository, uiHandler http.Handler) {
	mux.HandleFunc("GET /health", handleHealth)
	mux.HandleFunc("GET /api/v1/teams", handleListTeams(teams))
	mux.HandleFunc("GET /api/v1/seasons", handleListSeasons(svc))
	// POST /api/v1/seasons intentionally omitted. The demo runs a
	// single named Mini Premier League, seeded by cmd/api/main.go on
	// startup. Allowing public season creation would invite reviewers
	// to create stray seasons that the single-league UI cannot route to.
	mux.HandleFunc("GET /api/v1/seasons/{id}", handleGetSeason(svc, seasons))
	mux.HandleFunc("GET /api/v1/seasons/{id}/table", handleTable(svc))
	mux.HandleFunc("GET /api/v1/seasons/{id}/matches", handleListMatches(svc))
	mux.HandleFunc("POST /api/v1/seasons/{id}/play-week", handlePlayWeek(svc))
	mux.HandleFunc("POST /api/v1/seasons/{id}/play-all", handlePlayAll(svc))
	mux.HandleFunc("POST /api/v1/seasons/{id}/reset", handleReset(svc))
	mux.HandleFunc("PUT /api/v1/seasons/{id}/matches/{matchId}", handleEditMatch(svc))
	mux.HandleFunc("GET /api/v1/seasons/{id}/forecast", handleForecast(svc, teams))
	mux.HandleFunc("GET /api/v1/seasons/{id}/snapshot", handleSnapshot(svc, teams))
	if uiHandler != nil {
		mux.Handle("/", noCacheUI(uiHandler))
	}
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func handleListTeams(teams domain.TeamRepository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := teams.List(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		out := make([]teamDTO, len(list))
		for i, t := range list {
			out[i] = teamDTO{ID: t.ID, Name: t.Name, Strength: int(t.Strength)}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func handleListSeasons(svc *league.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := svc.ListSeasons(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		out := make([]seasonDTO, len(list))
		for i, s := range list {
			out[i] = seasonDTO{
				ID: s.ID, Name: s.Name, NumTeams: s.NumTeams, CreatedAt: s.CreatedAt,
				TotalWeeks: s.TotalWeeks(),
				// CurrentWeek is left off the list to avoid N round trips;
				// GET /seasons/{id} returns it.
			}
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func handleGetSeason(svc *league.Service, seasons domain.SeasonRepository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		season, err := seasons.Get(r.Context(), id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		current, err := svc.CurrentWeek(r.Context(), id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, seasonDTO{
			ID: season.ID, Name: season.Name, NumTeams: season.NumTeams,
			CreatedAt: season.CreatedAt, TotalWeeks: season.TotalWeeks(),
			CurrentWeek: current,
		})
	}
}

func handleTable(svc *league.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		rows, err := svc.CurrentTable(r.Context(), id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, toTableRowDTOs(rows))
	}
}

func handleListMatches(svc *league.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		weekPtr, err := parseOptionalWeek(r)
		if err != nil {
			writeError(w, r, err)
			return
		}
		if weekPtr != nil {
			ms, err := svc.WeekMatches(r.Context(), id, *weekPtr)
			if err != nil {
				writeError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, toMatchDTOs(ms))
			return
		}
		// Eager-load every fixture in one query (was N+1 across weeks).
		all, err := svc.AllMatches(r.Context(), id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, toMatchDTOs(all))
	}
}

func handlePlayWeek(svc *league.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		week, played, err := svc.PlayWeek(r.Context(), id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"week":    week,
			"matches": toMatchDTOs(played),
		})
	}
}

func handlePlayAll(svc *league.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		played, err := svc.PlayAll(r.Context(), id)
		if err != nil {
			writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"matches": toMatchDTOs(played),
		})
	}
}

func handleReset(svc *league.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		if err := svc.ResetSeason(r.Context(), id); err != nil {
			writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleEditMatch(svc *league.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		matchID, err := parseID("matchId", r.PathValue("matchId"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		var body editMatchRequest
		if err := decodeJSON(w, r, &body); err != nil {
			writeError(w, r, err)
			return
		}
		// maxGoals is a sanity ceiling so nonsense values can't corrupt
		// standings. Real PL scores sit well under 30; 99 is plenty.
		const maxGoals = 99
		if body.HomeGoals < 0 {
			writeError(w, r, domain.Invalid("home_goals", "must not be negative"))
			return
		}
		if body.HomeGoals > maxGoals {
			writeError(w, r, domain.Invalid("home_goals", fmt.Sprintf("must not exceed %d", maxGoals)))
			return
		}
		if body.AwayGoals < 0 {
			writeError(w, r, domain.Invalid("away_goals", "must not be negative"))
			return
		}
		if body.AwayGoals > maxGoals {
			writeError(w, r, domain.Invalid("away_goals", fmt.Sprintf("must not exceed %d", maxGoals)))
			return
		}
		if err := svc.EditMatch(r.Context(), id, matchID, domain.Score{Home: body.HomeGoals, Away: body.AwayGoals}); err != nil {
			writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleSnapshot(svc *league.Service, teams domain.TeamRepository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		weekPtr, err := parseOptionalWeek(r)
		if err != nil {
			writeError(w, r, err)
			return
		}
		snap, err := svc.SeasonSnapshot(r.Context(), id, weekPtr)
		if err != nil {
			writeError(w, r, err)
			return
		}
		names := map[int64]string{}
		if all, err := teams.List(r.Context()); err == nil {
			for _, t := range all {
				names[t.ID] = t.Name
			}
		}
		// Never let the browser cache a snapshot. The URL (/snapshot?week=N)
		// is stable but its body mutates whenever a result is edited, the
		// season is reset, or weeks are replayed. A max-age here makes the
		// browser serve a stale body on the very next fetch of the same
		// week, which reads as "edits don't update" or "reset did nothing".
		// The client already caches per week in memory and invalidates that
		// cache on every mutation, so HTTP caching buys nothing.
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, snapshotDTO{
			Season: seasonDTO{
				ID: snap.Season.ID, Name: snap.Season.Name,
				NumTeams: snap.Season.NumTeams, CreatedAt: snap.Season.CreatedAt,
				TotalWeeks: snap.TotalWeeks, CurrentWeek: snap.CurrentWeek,
			},
			Week:     snap.Week,
			Table:    toTableRowDTOs(snap.Table),
			Matches:  toMatchDTOs(snap.Matches),
			Forecast: toForecastDTO(weekPtr, snap.Forecast, names),
		})
	}
}

func handleForecast(svc *league.Service, teams domain.TeamRepository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID("id", r.PathValue("id"))
		if err != nil {
			writeError(w, r, err)
			return
		}
		weekPtr, err := parseOptionalWeek(r)
		if err != nil {
			writeError(w, r, err)
			return
		}
		fc, err := svc.Forecast(r.Context(), id, weekPtr)
		if err != nil {
			writeError(w, r, err)
			return
		}
		names := map[int64]string{}
		if all, err := teams.List(r.Context()); err == nil {
			for _, t := range all {
				names[t.ID] = t.Name
			}
		}
		// Never cache forecasts. A past week forecast is not immutable:
		// editing a result triggers reSnapshotFrom, which rewrites the
		// forecast snapshots from that week forward. Caching it would
		// pin a pre-edit prediction at a stable URL (/forecast?week=N).
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, toForecastDTO(weekPtr, fc, names))
	}
}

// parseID validates a path parameter as a positive int64 and tags
// any failure with the parameter name so the client knows which one.
func parseID(field, s string) (int64, error) {
	if s == "" {
		return 0, domain.Invalid(field, "must be provided")
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, domain.Invalid(field, "must be an integer")
	}
	if v <= 0 {
		return 0, domain.Invalid(field, "must be positive")
	}
	return v, nil
}

// parseOptionalWeek pulls the optional ?week=N query parameter and
// validates it as a non-negative integer. Returns (nil, nil) when the
// query parameter is absent.
func parseOptionalWeek(r *http.Request) (*int, error) {
	s := r.URL.Query().Get("week")
	if s == "" {
		return nil, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil, domain.Invalid("week", "must be an integer")
	}
	if n < 0 {
		return nil, domain.Invalid("week", "must not be negative")
	}
	return &n, nil
}
