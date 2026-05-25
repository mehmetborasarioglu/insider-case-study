package league

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
	"github.com/mehmetborasarioglu/insider-case-study/internal/scheduler"
)

func defaultTeams() []domain.Team {
	return []domain.Team{
		{ID: 1, Name: "A", Strength: 70},
		{ID: 2, Name: "B", Strength: 60},
		{ID: 3, Name: "C", Strength: 50},
		{ID: 4, Name: "D", Strength: 40},
	}
}

type harness struct {
	t         *testing.T
	teams     *fakeTeams
	seasons   *fakeSeasons
	matches   *fakeMatches
	snaps     *fakeSnaps
	predictor *scriptedPredictor
	champion  *fakeChampion
	svc       *Service
	now       time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	teams := defaultTeams()
	matches := newFakeMatches()
	h := &harness{
		t:         t,
		teams:     newFakeTeams(teams...),
		seasons:   newFakeSeasons(matches),
		matches:   matches,
		snaps:     newFakeSnaps(),
		predictor: &scriptedPredictor{result: domain.MatchResult{Score: domain.Score{Home: 1, Away: 0}}},
		champion: &fakeChampion{forecast: domain.ChampionshipForecast{
			{TeamID: 1, Probability: 0.4},
			{TeamID: 2, Probability: 0.3},
			{TeamID: 3, Probability: 0.2},
			{TeamID: 4, Probability: 0.1},
		}},
		now: time.Date(2026, 5, 25, 12, 0, 0, 0, time.UTC),
	}
	h.svc = New(Deps{
		Teams:     h.teams,
		Matches:   h.matches,
		Seasons:   h.seasons,
		Snapshots: h.snaps,
		Scheduler: scheduler.New(),
		Predictor: h.predictor,
		Champion:  h.champion,
		Scorer:    PremierScorer{},
		Sorter:    PremierSorter{},
		Clock:     func() time.Time { return h.now },
	})
	return h
}

func (h *harness) createSeason(t *testing.T) domain.Season {
	t.Helper()
	s, err := h.svc.CreateSeason(context.Background(), "S1", []int64{1, 2, 3, 4})
	if err != nil {
		t.Fatalf("CreateSeason: %v", err)
	}
	return s
}

func TestCreateSeasonHappy(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	if s.NumTeams != 4 {
		t.Errorf("NumTeams=%d, want 4", s.NumTeams)
	}
	if got := s.TotalWeeks(); got != 6 {
		t.Errorf("TotalWeeks=%d, want 6", got)
	}
	ms, _ := h.matches.ListBySeason(context.Background(), s.ID)
	if len(ms) != 12 {
		t.Errorf("fixtures=%d, want 12", len(ms))
	}
	for _, m := range ms {
		if m.Played {
			t.Errorf("fixture %d should be unplayed at creation", m.Fixture.ID)
		}
	}
}

func TestCreateSeasonRejectsOddTeams(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	_, err := h.svc.CreateSeason(context.Background(), "bad", []int64{1, 2, 3})
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput, got %v", err)
	}
}

func TestSeasonLockReclaimed(t *testing.T) {
	t.Parallel()
	svc := newHarness(t).svc
	count := func() int {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return len(svc.locks)
	}

	// A single acquire/release leaves nothing behind.
	svc.unlockSeason(1, svc.lockSeason(1))
	if n := count(); n != 0 {
		t.Fatalf("after one cycle want 0 locks, got %d", n)
	}

	// Hammer a handful of seasons from many goroutines. The map must
	// drain back to empty and the race detector must stay quiet.
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				id := int64(j % 5)
				svc.unlockSeason(id, svc.lockSeason(id))
			}
		}()
	}
	wg.Wait()
	if n := count(); n != 0 {
		t.Errorf("locks map should drain to 0, got %d", n)
	}
}

func TestPlayWeekFirst(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	week, played, err := h.svc.PlayWeek(context.Background(), s.ID)
	if err != nil {
		t.Fatalf("PlayWeek: %v", err)
	}
	if week != 1 {
		t.Errorf("week=%d, want 1", week)
	}
	if len(played) != 2 {
		t.Errorf("played count=%d, want 2", len(played))
	}
	if h.snaps.saveCount != 1 {
		t.Errorf("save count=%d, want 1", h.snaps.saveCount)
	}
	_, err = h.snaps.Get(context.Background(), s.ID, 1)
	if err != nil {
		t.Errorf("snapshot for week 1 missing: %v", err)
	}
}

func TestPlayWeekAdvances(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	for i := 1; i <= 3; i++ {
		w, _, err := h.svc.PlayWeek(context.Background(), s.ID)
		if err != nil {
			t.Fatalf("PlayWeek %d: %v", i, err)
		}
		if w != i {
			t.Fatalf("week %d returned, want %d", w, i)
		}
	}
}

func TestPlayWeekComplete(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	if _, err := h.svc.PlayAll(context.Background(), s.ID); err != nil {
		t.Fatalf("PlayAll: %v", err)
	}
	_, _, err := h.svc.PlayWeek(context.Background(), s.ID)
	if !errors.Is(err, domain.ErrSeasonComplete) {
		t.Fatalf("want ErrSeasonComplete, got %v", err)
	}
}

func TestPlayAllSnapshots(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	if _, err := h.svc.PlayAll(context.Background(), s.ID); err != nil {
		t.Fatalf("PlayAll: %v", err)
	}
	if h.snaps.saveCount != 6 {
		t.Errorf("saveCount=%d, want 6", h.snaps.saveCount)
	}
	snaps, _ := h.snaps.ListBySeason(context.Background(), s.ID)
	if len(snaps) != 6 {
		t.Errorf("snapshots stored=%d, want 6", len(snaps))
	}
	for i, snap := range snaps {
		if snap.Week != i+1 {
			t.Errorf("position %d has week %d", i, snap.Week)
		}
	}
}

func TestEditMatchReSnapshots(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	if _, err := h.svc.PlayAll(context.Background(), s.ID); err != nil {
		t.Fatalf("PlayAll: %v", err)
	}
	// After PlayAll: 6 PlayWeek calls = 6 Champion calls.
	if h.champion.calls != 6 {
		t.Fatalf("baseline champion calls = %d, want 6", h.champion.calls)
	}
	baselineSaves := h.snaps.saveCount

	// Find a week-3 match.
	all, _ := h.matches.ListBySeason(context.Background(), s.ID)
	var target domain.Match
	for _, m := range all {
		if m.Fixture.Week == 3 {
			target = m
			break
		}
	}
	if target.Fixture.ID == 0 {
		t.Fatal("no week-3 match found")
	}

	if err := h.svc.EditMatch(context.Background(), s.ID, target.Fixture.ID, domain.Score{Home: 5, Away: 5}); err != nil {
		t.Fatalf("EditMatch: %v", err)
	}

	// Re-snapshot from week 3 through week 6 = 4 additional Champion calls
	// and 4 additional Save calls.
	if got := h.champion.calls - 6; got != 4 {
		t.Errorf("re-snapshot champion calls=%d, want 4", got)
	}
	if got := h.snaps.saveCount - baselineSaves; got != 4 {
		t.Errorf("re-snapshot save calls=%d, want 4", got)
	}

	// Score on disk reflects the edit.
	got, _ := h.matches.Get(context.Background(), target.Fixture.ID)
	if got.Score != (domain.Score{Home: 5, Away: 5}) {
		t.Errorf("edited score=%v, want 5-5", got.Score)
	}
}

func TestEditMatchUnplayed(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	all, _ := h.matches.ListBySeason(context.Background(), s.ID)
	err := h.svc.EditMatch(context.Background(), s.ID, all[0].Fixture.ID, domain.Score{Home: 1, Away: 1})
	if !errors.Is(err, domain.ErrNotPlayed) {
		t.Fatalf("want ErrNotPlayed, got %v", err)
	}
}

func TestEditMatchWrongSeason(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	_, _, _ = h.svc.PlayWeek(context.Background(), s.ID)
	all, _ := h.matches.ListBySeason(context.Background(), s.ID)
	// Look up the first played match.
	var matchID int64
	for _, m := range all {
		if m.Played {
			matchID = m.Fixture.ID
			break
		}
	}
	if matchID == 0 {
		t.Fatal("no played match")
	}
	err := h.svc.EditMatch(context.Background(), s.ID+999, matchID, domain.Score{Home: 0, Away: 0})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestResetSeason(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	if _, err := h.svc.PlayAll(context.Background(), s.ID); err != nil {
		t.Fatalf("PlayAll: %v", err)
	}
	if err := h.svc.ResetSeason(context.Background(), s.ID); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	all, _ := h.matches.ListBySeason(context.Background(), s.ID)
	for _, m := range all {
		if m.Played {
			t.Errorf("match %d still played after reset", m.Fixture.ID)
		}
	}
	snaps, _ := h.snaps.ListBySeason(context.Background(), s.ID)
	if len(snaps) != 0 {
		t.Errorf("snapshots not cleared: %d remain", len(snaps))
	}
}

func TestConcurrentPlayWeek(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)

	// Fire two PlayWeek concurrently. Exactly one should succeed at week 1
	// (the lock serializes; the second call sees week 1 done and plays week 2).
	var wg sync.WaitGroup
	wg.Add(2)
	weeks := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			defer wg.Done()
			w, _, err := h.svc.PlayWeek(context.Background(), s.ID)
			if err != nil {
				t.Errorf("PlayWeek: %v", err)
				return
			}
			weeks <- w
		}()
	}
	wg.Wait()
	close(weeks)

	got := make(map[int]bool)
	for w := range weeks {
		got[w] = true
	}
	if !got[1] || !got[2] {
		t.Errorf("expected weeks {1,2}, got %v", got)
	}

	// Total predict calls: 2 weeks * 2 matches each = 4.
	if h.predictor.calls != 4 {
		t.Errorf("predictor calls=%d, want 4", h.predictor.calls)
	}
}

func TestForecastLive(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	_, _, _ = h.svc.PlayWeek(context.Background(), s.ID)
	// Reset call count for clarity.
	beforeCalls := h.champion.calls
	beforeGetSnapshot := h.snaps.byKey // not changed by a Get

	_, err := h.svc.Forecast(context.Background(), s.ID, nil)
	if err != nil {
		t.Fatalf("Forecast: %v", err)
	}
	if h.champion.calls != beforeCalls+1 {
		t.Errorf("Forecast(nil) should call Champion once, got delta %d", h.champion.calls-beforeCalls)
	}
	if len(h.snaps.byKey) != len(beforeGetSnapshot) {
		t.Errorf("Forecast(nil) should not write snapshots")
	}
}

func TestForecastByWeek(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := h.createSeason(t)
	if _, err := h.svc.PlayAll(context.Background(), s.ID); err != nil {
		t.Fatalf("PlayAll: %v", err)
	}
	w := 4
	fc, err := h.svc.Forecast(context.Background(), s.ID, &w)
	if err != nil {
		t.Fatalf("Forecast(week=4): %v", err)
	}
	if len(fc) != 4 {
		t.Errorf("forecast entries=%d, want 4", len(fc))
	}
	// Unknown week returns ErrNotFound.
	missing := 99
	_, err = h.svc.Forecast(context.Background(), s.ID, &missing)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("want ErrNotFound for missing week, got %v", err)
	}
}
