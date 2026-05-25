package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// TeamRepository is the Postgres implementation of domain.TeamRepository.
type TeamRepository struct{ pool *pgxpool.Pool }

// NewTeamRepository returns a TeamRepository bound to the given pool.
func NewTeamRepository(p *pgxpool.Pool) *TeamRepository { return &TeamRepository{pool: p} }

// List returns all teams ordered by ID.
func (r *TeamRepository) List(ctx context.Context) ([]domain.Team, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, name, strength FROM teams ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("teams list: %w", err)
	}
	return scanTeams(rows)
}

// ListBySeason returns the teams in one season via a single JOIN query.
func (r *TeamRepository) ListBySeason(ctx context.Context, seasonID int64) ([]domain.Team, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT t.id, t.name, t.strength
		FROM teams t
		JOIN season_teams st ON st.team_id = t.id
		WHERE st.season_id = $1
		ORDER BY t.id`, seasonID)
	if err != nil {
		return nil, fmt.Errorf("teams list by season: %w", err)
	}
	return scanTeams(rows)
}

// scanTeams drains and closes a team result set.
func scanTeams(rows pgx.Rows) ([]domain.Team, error) {
	defer rows.Close()
	var out []domain.Team
	for rows.Next() {
		var (
			id       int64
			name     string
			strength int
		)
		if err := rows.Scan(&id, &name, &strength); err != nil {
			return nil, fmt.Errorf("teams scan: %w", err)
		}
		out = append(out, domain.Team{ID: id, Name: name, Strength: domain.Strength(strength)})
	}
	return out, rows.Err()
}

// Get returns a single team or domain.ErrNotFound.
func (r *TeamRepository) Get(ctx context.Context, id int64) (domain.Team, error) {
	var (
		name     string
		strength int
	)
	err := r.pool.QueryRow(ctx, `SELECT name, strength FROM teams WHERE id=$1`, id).
		Scan(&name, &strength)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Team{}, fmt.Errorf("team %d: %w", id, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Team{}, fmt.Errorf("team get: %w", err)
	}
	return domain.Team{ID: id, Name: name, Strength: domain.Strength(strength)}, nil
}

var _ domain.TeamRepository = (*TeamRepository)(nil)
