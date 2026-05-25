//go:build integration

package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

func openTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := New(ctx, dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `
		TRUNCATE forecast_snapshots, matches, season_teams, seasons, teams RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO teams(name, strength) VALUES
			('Chelsea', 85),
			('Arsenal', 80),
			('Manchester City', 90),
			('Liverpool', 88)`); err != nil {
		t.Fatalf("seed teams: %v", err)
	}
	return pool
}

func TestTeamRepoRoundTrip(t *testing.T) {
	pool := openTestDB(t)
	repo := NewTeamRepository(pool)
	ctx := context.Background()

	list, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 4 {
		t.Fatalf("got %d teams, want 4", len(list))
	}
	got, err := repo.Get(ctx, list[0].ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != list[0] {
		t.Errorf("get mismatch: %+v vs %+v", got, list[0])
	}
	if _, err := repo.Get(ctx, 9999); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
}

func TestSeasonAndMatches(t *testing.T) {
	pool := openTestDB(t)
	teams := NewTeamRepository(pool)
	seasons := NewSeasonRepository(pool)
	matches := NewMatchRepository(pool)
	ctx := context.Background()

	allTeams, _ := teams.List(ctx)
	ids := []int64{allTeams[0].ID, allTeams[1].ID, allTeams[2].ID, allTeams[3].ID}
	season, err := seasons.Create(ctx, "S1", ids)
	if err != nil {
		t.Fatalf("create season: %v", err)
	}
	if season.NumTeams != 4 {
		t.Errorf("NumTeams=%d, want 4", season.NumTeams)
	}
	got, err := seasons.Get(ctx, season.ID)
	if err != nil {
		t.Fatalf("season get: %v", err)
	}
	if got.ID != season.ID {
		t.Errorf("ID mismatch %d vs %d", got.ID, season.ID)
	}

	// Manually insert 12 fixtures (mirrors what scheduler+service would do).
	plans := []domain.FixturePlan{
		{Week: 1, HomeID: ids[0], AwayID: ids[1]},
		{Week: 1, HomeID: ids[2], AwayID: ids[3]},
		{Week: 2, HomeID: ids[0], AwayID: ids[2]},
		{Week: 2, HomeID: ids[1], AwayID: ids[3]},
		{Week: 3, HomeID: ids[0], AwayID: ids[3]},
		{Week: 3, HomeID: ids[1], AwayID: ids[2]},
		{Week: 4, HomeID: ids[1], AwayID: ids[0]},
		{Week: 4, HomeID: ids[3], AwayID: ids[2]},
		{Week: 5, HomeID: ids[2], AwayID: ids[0]},
		{Week: 5, HomeID: ids[3], AwayID: ids[1]},
		{Week: 6, HomeID: ids[3], AwayID: ids[0]},
		{Week: 6, HomeID: ids[2], AwayID: ids[1]},
	}
	if err := matches.InsertFixtures(ctx, season.ID, plans); err != nil {
		t.Fatalf("insert fixtures: %v", err)
	}
	listed, err := matches.ListBySeason(ctx, season.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(listed) != 12 {
		t.Errorf("listed=%d, want 12", len(listed))
	}
	wk1, _ := matches.ListByWeek(ctx, season.ID, 1)
	if len(wk1) != 2 {
		t.Errorf("week 1 = %d, want 2", len(wk1))
	}

	// RecordResult
	target := listed[0]
	now := time.Now().UTC()
	if err := matches.RecordResult(ctx, target.Fixture.ID, domain.Score{Home: 2, Away: 1}, now); err != nil {
		t.Fatalf("record: %v", err)
	}
	// Twice -> ErrAlreadyPlayed
	err = matches.RecordResult(ctx, target.Fixture.ID, domain.Score{Home: 0, Away: 0}, now)
	if !errors.Is(err, domain.ErrAlreadyPlayed) {
		t.Errorf("want ErrAlreadyPlayed, got %v", err)
	}
	// Reread and verify score persisted.
	got2, _ := matches.Get(ctx, target.Fixture.ID)
	if !got2.Played || got2.Score != (domain.Score{Home: 2, Away: 1}) {
		t.Errorf("expected played 2-1, got %+v", got2)
	}

	// OverwriteResult succeeds on played, fails on unplayed. played_at
	// is deliberately preserved so Elo replay ordering survives edits.
	if err := matches.OverwriteResult(ctx, target.Fixture.ID, domain.Score{Home: 5, Away: 5}); err != nil {
		t.Errorf("overwrite: %v", err)
	}
	unplayed := listed[1].Fixture.ID
	if err := matches.OverwriteResult(ctx, unplayed, domain.Score{Home: 1, Away: 1}); !errors.Is(err, domain.ErrNotPlayed) {
		t.Errorf("want ErrNotPlayed, got %v", err)
	}

	// DeleteResults
	if err := matches.DeleteResults(ctx, season.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	after, _ := matches.ListBySeason(ctx, season.ID)
	for _, m := range after {
		if m.Played {
			t.Errorf("match %d still played after delete", m.Fixture.ID)
		}
	}

	// Composite FK should reject a match referencing a team outside the season.
	other, _ := seasons.Create(ctx, "S2", []int64{ids[0], ids[1]})
	bad := []domain.FixturePlan{
		{Week: 1, HomeID: ids[0], AwayID: ids[2]}, // ids[2] not in season s2
	}
	if err := matches.InsertFixtures(ctx, other.ID, bad); err == nil {
		t.Errorf("expected FK violation, got nil")
	}
}

func TestSnapshotRepoUpsert(t *testing.T) {
	pool := openTestDB(t)
	teams := NewTeamRepository(pool)
	seasons := NewSeasonRepository(pool)
	snaps := NewSnapshotRepository(pool)
	ctx := context.Background()

	allTeams, _ := teams.List(ctx)
	ids := []int64{allTeams[0].ID, allTeams[1].ID, allTeams[2].ID, allTeams[3].ID}
	season, _ := seasons.Create(ctx, "S1", ids)

	fc := domain.ChampionshipForecast{
		{TeamID: ids[0], Probability: 0.5},
		{TeamID: ids[1], Probability: 0.3},
		{TeamID: ids[2], Probability: 0.15},
		{TeamID: ids[3], Probability: 0.05},
	}
	if err := snaps.Save(ctx, season.ID, 1, fc); err != nil {
		t.Fatalf("save: %v", err)
	}

	// Save again with different probabilities (upsert).
	fc[0].Probability = 0.9
	fc[1].Probability = 0.05
	fc[2].Probability = 0.03
	fc[3].Probability = 0.02
	if err := snaps.Save(ctx, season.ID, 1, fc); err != nil {
		t.Fatalf("re-save: %v", err)
	}

	got, err := snaps.Get(ctx, season.ID, 1)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(got) != 4 {
		t.Errorf("len=%d, want 4", len(got))
	}
	if got[0].Probability != 0.9 {
		t.Errorf("top prob=%v, want 0.9", got[0].Probability)
	}

	// Save a second week and list.
	if err := snaps.Save(ctx, season.ID, 2, fc); err != nil {
		t.Fatalf("save week 2: %v", err)
	}
	list, err := snaps.ListBySeason(ctx, season.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 || list[0].Week != 1 || list[1].Week != 2 {
		t.Errorf("list order wrong: %+v", list)
	}

	// Get missing week.
	if _, err := snaps.Get(ctx, season.ID, 99); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}

	// Delete clears everything.
	if err := snaps.DeleteBySeason(ctx, season.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	after, _ := snaps.ListBySeason(ctx, season.ID)
	if len(after) != 0 {
		t.Errorf("after delete: %d remain", len(after))
	}
}

func TestMigrationIdempotency(t *testing.T) {
	pool := openTestDB(t)
	pool.Close() // close the one openTestDB opened
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dsn := os.Getenv("DATABASE_URL")

	p1, err := New(ctx, dsn)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	p1.Close()
	p2, err := New(ctx, dsn)
	if err != nil {
		t.Fatalf("second open (idempotency): %v", err)
	}
	p2.Close()
}
