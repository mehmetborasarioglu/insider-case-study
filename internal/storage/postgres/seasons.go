package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// SeasonRepository is the Postgres implementation of domain.SeasonRepository.
type SeasonRepository struct{ pool *pgxpool.Pool }

// NewSeasonRepository returns a SeasonRepository bound to the given pool.
func NewSeasonRepository(p *pgxpool.Pool) *SeasonRepository { return &SeasonRepository{pool: p} }

// Create inserts the season and its season_teams memberships in one
// transaction, returning the row with its assigned ID and created_at.
func (r *SeasonRepository) Create(ctx context.Context, name string, teamIDs []int64) (domain.Season, error) {
	var season domain.Season
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO seasons(name, num_teams)
			VALUES($1, $2)
			RETURNING id, name, num_teams, created_at`,
			name, len(teamIDs),
		).Scan(&season.ID, &season.Name, &season.NumTeams, &season.CreatedAt); err != nil {
			return fmt.Errorf("insert season: %w", err)
		}
		batch := &pgx.Batch{}
		for _, id := range teamIDs {
			batch.Queue(`INSERT INTO season_teams(season_id, team_id) VALUES($1, $2)`,
				season.ID, id)
		}
		br := tx.SendBatch(ctx, batch)
		defer br.Close()
		for range teamIDs {
			if _, err := br.Exec(); err != nil {
				return fmt.Errorf("insert season_teams: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return domain.Season{}, err
	}
	return season, nil
}

// CreateWithFixtures inserts the season, its memberships, and its
// fixtures in one transaction. It all commits or it all rolls back, so
// the caller gets either a playable season or an error.
func (r *SeasonRepository) CreateWithFixtures(
	ctx context.Context, name string, teamIDs []int64, fixtures []domain.FixturePlan,
) (domain.Season, error) {
	var season domain.Season
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO seasons(name, num_teams)
			VALUES($1, $2)
			RETURNING id, name, num_teams, created_at`,
			name, len(teamIDs),
		).Scan(&season.ID, &season.Name, &season.NumTeams, &season.CreatedAt); err != nil {
			return fmt.Errorf("insert season: %w", err)
		}
		batch := &pgx.Batch{}
		for _, id := range teamIDs {
			batch.Queue(`INSERT INTO season_teams(season_id, team_id) VALUES($1, $2)`,
				season.ID, id)
		}
		for _, f := range fixtures {
			batch.Queue(
				`INSERT INTO matches(season_id, week, home_id, away_id) VALUES($1, $2, $3, $4)`,
				season.ID, f.Week, f.HomeID, f.AwayID)
		}
		br := tx.SendBatch(ctx, batch)
		defer br.Close()
		for i := 0; i < len(teamIDs)+len(fixtures); i++ {
			if _, err := br.Exec(); err != nil {
				return fmt.Errorf("insert season_teams/fixtures (statement %d): %w", i, err)
			}
		}
		return nil
	})
	if err != nil {
		return domain.Season{}, err
	}
	return season, nil
}

// Get returns a single season or domain.ErrNotFound.
func (r *SeasonRepository) Get(ctx context.Context, id int64) (domain.Season, error) {
	var s domain.Season
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, num_teams, created_at FROM seasons WHERE id=$1`, id,
	).Scan(&s.ID, &s.Name, &s.NumTeams, &s.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Season{}, fmt.Errorf("season %d: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Season{}, fmt.Errorf("season get: %w", err)
	}
	return s, nil
}

// List returns every season ordered by created_at descending.
func (r *SeasonRepository) List(ctx context.Context) ([]domain.Season, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, num_teams, created_at FROM seasons ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("seasons list: %w", err)
	}
	defer rows.Close()
	var out []domain.Season
	for rows.Next() {
		var s domain.Season
		if err := rows.Scan(&s.ID, &s.Name, &s.NumTeams, &s.CreatedAt); err != nil {
			return nil, fmt.Errorf("seasons scan: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

var _ domain.SeasonRepository = (*SeasonRepository)(nil)
