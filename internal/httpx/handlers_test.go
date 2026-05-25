package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
	"github.com/mehmetborasarioglu/insider-case-study/internal/league"
	"github.com/mehmetborasarioglu/insider-case-study/internal/scheduler"
)

// ---- shared in-memory fakes (parallels league/fakes_test.go but lives in
// httpx to avoid cross-package leakage of test helpers).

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

type fakeSeasons struct {
	mu      sync.Mutex
	next    int64
	byID    map[int64]domain.Season
	matches *fakeMatches
}

func newFakeSeasons(matches *fakeMatches) *fakeSeasons {
	return &fakeSeasons{byID: map[int64]domain.Season{}, matches: matches}
}
func (f *fakeSeasons) Create(_ context.Context, name string, ids []int64) (domain.Season, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	s := domain.Season{ID: f.next, Name: name, NumTeams: len(ids), CreatedAt: time.Now()}
	f.byID[s.ID] = s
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

type fakeMatches struct {
	mu   sync.Mutex
	next int64
	byID map[int64]domain.Match
}

func newFakeMatches() *fakeMatches { return &fakeMatches{byID: map[int64]domain.Match{}} }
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
		f.byID[f.next] = domain.Match{Fixture: domain.Fixture{ID: f.next, SeasonID: seasonID, Week: p.Week, HomeID: p.HomeID, AwayID: p.AwayID}}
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

type snapKey struct {
	seasonID int64
	week     int
}
type fakeSnaps struct {
	mu    sync.Mutex
	byKey map[snapKey]domain.ChampionshipForecast
}

func newFakeSnaps() *fakeSnaps { return &fakeSnaps{byKey: map[snapKey]domain.ChampionshipForecast{}} }
func (f *fakeSnaps) Save(_ context.Context, seasonID int64, week int, fc domain.ChampionshipForecast) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byKey[snapKey{seasonID, week}] = append(domain.ChampionshipForecast(nil), fc...)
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
			out = append(out, domain.WeekSnapshot{Week: k.week, Forecast: v})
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

type fixedPredictor struct{}

func (fixedPredictor) PredictMatch(_ context.Context, _, _ domain.Team) (domain.MatchResult, error) {
	return domain.MatchResult{Score: domain.Score{Home: 1, Away: 0}}, nil
}

type fixedChampion struct{}

func (fixedChampion) PredictChampionship(_ context.Context, st domain.SeasonState) (domain.ChampionshipForecast, error) {
	out := make(domain.ChampionshipForecast, 0, len(st.Teams))
	share := 1.0 / float64(len(st.Teams))
	for _, t := range st.Teams {
		out = append(out, domain.ForecastEntry{TeamID: t.ID, Probability: domain.Probability(share)})
	}
	return out, nil
}

// ---- test harness

type testServer struct {
	*httptest.Server
	teams   *fakeTeams
	seasons *fakeSeasons
	matches *fakeMatches
	snaps   *fakeSnaps
	svc     *league.Service
}

func newServer(t *testing.T) *testServer {
	t.Helper()
	teams := newFakeTeams(
		domain.Team{ID: 1, Name: "A", Strength: 50},
		domain.Team{ID: 2, Name: "B", Strength: 50},
		domain.Team{ID: 3, Name: "C", Strength: 50},
		domain.Team{ID: 4, Name: "D", Strength: 50},
	)
	matches := newFakeMatches()
	seasons := newFakeSeasons(matches)
	snaps := newFakeSnaps()
	svc := league.New(league.Deps{
		Teams: teams, Matches: matches, Seasons: seasons, Snapshots: snaps,
		Scheduler: scheduler.New(),
		Predictor: fixedPredictor{}, Champion: fixedChampion{},
		Scorer: league.PremierScorer{}, Sorter: league.PremierSorter{},
		Clock: time.Now,
	})
	mux := http.NewServeMux()
	Register(mux, svc, teams, seasons, nil)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &testServer{Server: srv, teams: teams, seasons: seasons, matches: matches, snaps: snaps, svc: svc}
}

// createSeason seeds a 4-team Mini Premier League via the service layer.
// Used by tests as a replacement for the (removed) POST /api/v1/seasons
// HTTP route, which the demo no longer exposes.
func (s *testServer) createSeason(t *testing.T) int64 {
	t.Helper()
	season, err := s.svc.CreateSeason(context.Background(), "S1", []int64{1, 2, 3, 4})
	if err != nil {
		t.Fatalf("createSeason: %v", err)
	}
	return season.ID
}

func (s *testServer) do(t *testing.T, method, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp, out
}

// ---- tests

func TestHealth(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	resp, body := s.do(t, "GET", "/health", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if string(body) != "{\"ok\":true}\n" {
		t.Errorf("body=%q", body)
	}
}

func TestListTeams(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	resp, body := s.do(t, "GET", "/api/v1/teams", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	var out []teamDTO
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out) != 4 {
		t.Errorf("teams=%d, want 4", len(out))
	}
}

func TestPlayWeekFlow(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)

	resp, body := s.do(t, "POST", "/api/v1/seasons/1/play-week", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	var out struct {
		Week    int        `json:"week"`
		Matches []matchDTO `json:"matches"`
	}
	json.Unmarshal(body, &out)
	if out.Week != 1 || len(out.Matches) != 2 {
		t.Errorf("got week=%d matches=%d", out.Week, len(out.Matches))
	}
}

func TestPlayWeekWhenComplete(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	s.do(t, "POST", "/api/v1/seasons/1/play-all", nil)
	resp, _ := s.do(t, "POST", "/api/v1/seasons/1/play-week", nil)
	if resp.StatusCode != 409 {
		t.Errorf("status=%d, want 409", resp.StatusCode)
	}
}

func TestEditMatchUnplayed(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	// First match has ID 1 in the fake.
	resp, _ := s.do(t, "PUT", "/api/v1/seasons/1/matches/1", editMatchRequest{HomeGoals: 2, AwayGoals: 2})
	if resp.StatusCode != 409 {
		t.Errorf("status=%d, want 409 (ErrNotPlayed)", resp.StatusCode)
	}
}

func TestEditMatchHappy(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	s.do(t, "POST", "/api/v1/seasons/1/play-week", nil)
	// Match ID 1 should now be played.
	resp, _ := s.do(t, "PUT", "/api/v1/seasons/1/matches/1", editMatchRequest{HomeGoals: 3, AwayGoals: 3})
	if resp.StatusCode != 204 {
		t.Errorf("status=%d, want 204", resp.StatusCode)
	}
}

func TestForecastByWeekMissing(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	resp, _ := s.do(t, "GET", "/api/v1/seasons/1/forecast?week=99", nil)
	if resp.StatusCode != 404 {
		t.Errorf("status=%d, want 404", resp.StatusCode)
	}
}

func TestForecastLive(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	s.do(t, "POST", "/api/v1/seasons/1/play-week", nil)
	resp, body := s.do(t, "GET", "/api/v1/seasons/1/forecast", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	var out forecastDTO
	json.Unmarshal(body, &out)
	if out.Week != nil {
		t.Errorf("live forecast should not have a week field")
	}
	if len(out.Entries) != 4 {
		t.Errorf("entries=%d, want 4", len(out.Entries))
	}
}

func TestReset(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	s.do(t, "POST", "/api/v1/seasons/1/play-all", nil)
	resp, _ := s.do(t, "POST", "/api/v1/seasons/1/reset", nil)
	if resp.StatusCode != 204 {
		t.Errorf("reset status=%d, want 204", resp.StatusCode)
	}
	// Table should be back to zero.
	resp, body := s.do(t, "GET", "/api/v1/seasons/1/table", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("table status=%d", resp.StatusCode)
	}
	var rows []tableRowDTO
	json.Unmarshal(body, &rows)
	for _, r := range rows {
		if r.Played != 0 {
			t.Errorf("team %d still has played=%d after reset", r.TeamID, r.Played)
		}
	}
}

func TestSnapshotEndpoint(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	s.do(t, "POST", "/api/v1/seasons/1/play-week", nil)
	resp, body := s.do(t, "GET", "/api/v1/seasons/1/snapshot", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	var out snapshotDTO
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Season.NumTeams != 4 {
		t.Errorf("season.num_teams=%d, want 4", out.Season.NumTeams)
	}
	if len(out.Table) != 4 {
		t.Errorf("table rows=%d, want 4", len(out.Table))
	}
	if len(out.Forecast.Entries) != 4 {
		t.Errorf("forecast entries=%d, want 4", len(out.Forecast.Entries))
	}
	// Default week is the latest played (1 after playing week 1).
	if out.Week != 1 {
		t.Errorf("default snapshot week=%d, want 1", out.Week)
	}
}

func TestSnapshotByWeek(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	s.do(t, "POST", "/api/v1/seasons/1/play-all", nil)
	resp, body := s.do(t, "GET", "/api/v1/seasons/1/snapshot?week=4", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	var out snapshotDTO
	json.Unmarshal(body, &out)
	if out.Week != 4 {
		t.Errorf("week=%d, want 4", out.Week)
	}
	if len(out.Matches) != 2 {
		t.Errorf("week 4 matches=%d, want 2", len(out.Matches))
	}
}

// A past week snapshot or forecast lives at a stable URL but its body
// changes on edit/reset/replay. It must never be HTTP cached, or the
// browser serves a pre-mutation body and the UI looks frozen.
func TestSnapshotAndForecastAreNotCacheable(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	s.do(t, "POST", "/api/v1/seasons/1/play-all", nil)

	for _, path := range []string{
		"/api/v1/seasons/1/snapshot?week=2", // past week
		"/api/v1/seasons/1/snapshot",        // live
		"/api/v1/seasons/1/forecast?week=2", // past week
		"/api/v1/seasons/1/forecast",        // live
	} {
		resp, body := s.do(t, "GET", path, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("%s status=%d body=%s", path, resp.StatusCode, body)
		}
		if got := resp.Header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s Cache-Control=%q, want no-store", path, got)
		}
	}
}

func TestGetSeasonMetadata(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	s.createSeason(t)
	s.do(t, "POST", "/api/v1/seasons/1/play-week", nil)
	resp, body := s.do(t, "GET", "/api/v1/seasons/1", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	var out seasonDTO
	json.Unmarshal(body, &out)
	if out.TotalWeeks != 6 || out.CurrentWeek != 2 {
		t.Errorf("got total=%d current=%d", out.TotalWeeks, out.CurrentWeek)
	}
}
