package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// SnapshotRepository is the Postgres implementation of
// domain.ForecastSnapshotRepository.
type SnapshotRepository struct{ pool *pgxpool.Pool }

// NewSnapshotRepository returns a SnapshotRepository bound to the pool.
func NewSnapshotRepository(p *pgxpool.Pool) *SnapshotRepository {
	return &SnapshotRepository{pool: p}
}

// Save upserts every entry of the forecast for one (season, week).
func (r *SnapshotRepository) Save(ctx context.Context, seasonID int64, week int, fc domain.ChampionshipForecast) error {
	if len(fc) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, e := range fc {
		batch.Queue(`
			INSERT INTO forecast_snapshots(season_id, week, team_id, probability)
			VALUES($1, $2, $3, $4)
			ON CONFLICT(season_id, week, team_id)
			DO UPDATE SET probability = EXCLUDED.probability`,
			seasonID, week, e.TeamID, float64(e.Probability))
	}
	br := r.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range fc {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("snapshot save: %w", err)
		}
	}
	return nil
}

// Get returns the snapshot for one (season, week) sorted by
// probability descending. Returns domain.ErrNotFound when no rows
// exist for that week.
func (r *SnapshotRepository) Get(ctx context.Context, seasonID int64, week int) (domain.ChampionshipForecast, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT team_id, probability FROM forecast_snapshots
		WHERE season_id=$1 AND week=$2
		ORDER BY probability DESC, team_id ASC`, seasonID, week)
	if err != nil {
		return nil, fmt.Errorf("snapshot get: %w", err)
	}
	defer rows.Close()
	var fc domain.ChampionshipForecast
	for rows.Next() {
		var (
			teamID int64
			prob   float64
		)
		if err := rows.Scan(&teamID, &prob); err != nil {
			return nil, fmt.Errorf("snapshot scan: %w", err)
		}
		fc = append(fc, domain.ForecastEntry{
			TeamID:      teamID,
			Probability: domain.Probability(prob),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(fc) == 0 {
		return nil, fmt.Errorf("snapshot s=%d w=%d: %w", seasonID, week, domain.ErrNotFound)
	}
	return fc, nil
}

// ListBySeason returns every per week snapshot ordered ascending by week.
func (r *SnapshotRepository) ListBySeason(ctx context.Context, seasonID int64) ([]domain.WeekSnapshot, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT week, team_id, probability FROM forecast_snapshots
		WHERE season_id=$1
		ORDER BY week ASC, probability DESC, team_id ASC`, seasonID)
	if err != nil {
		return nil, fmt.Errorf("snapshot list: %w", err)
	}
	defer rows.Close()

	byWeek := map[int]domain.ChampionshipForecast{}
	var order []int
	for rows.Next() {
		var (
			w      int
			teamID int64
			prob   float64
		)
		if err := rows.Scan(&w, &teamID, &prob); err != nil {
			return nil, fmt.Errorf("snapshot list scan: %w", err)
		}
		if _, ok := byWeek[w]; !ok {
			order = append(order, w)
		}
		byWeek[w] = append(byWeek[w], domain.ForecastEntry{
			TeamID:      teamID,
			Probability: domain.Probability(prob),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]domain.WeekSnapshot, 0, len(order))
	for _, w := range order {
		out = append(out, domain.WeekSnapshot{Week: w, Forecast: byWeek[w]})
	}
	return out, nil
}

// DeleteBySeason removes every snapshot for the season.
func (r *SnapshotRepository) DeleteBySeason(ctx context.Context, seasonID int64) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM forecast_snapshots WHERE season_id=$1`, seasonID)
	if err != nil {
		return fmt.Errorf("snapshot delete: %w", err)
	}
	return nil
}

var _ domain.ForecastSnapshotRepository = (*SnapshotRepository)(nil)
