package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// MatchRepository is the Postgres implementation of domain.MatchRepository.
type MatchRepository struct{ pool *pgxpool.Pool }

// NewMatchRepository returns a MatchRepository bound to the given pool.
func NewMatchRepository(p *pgxpool.Pool) *MatchRepository { return &MatchRepository{pool: p} }

// matchRow mirrors the matches table and handles the NULL-to-zero
// conversion before producing a domain.Match.
type matchRow struct {
	ID        int64
	SeasonID  int64
	Week      int
	HomeID    int64
	AwayID    int64
	HomeGoals pgtype.Int4
	AwayGoals pgtype.Int4
	Played    bool
	PlayedAt  pgtype.Timestamptz
}

func (r matchRow) toDomain() domain.Match {
	m := domain.Match{
		Fixture: domain.Fixture{
			ID:       r.ID,
			SeasonID: r.SeasonID,
			Week:     r.Week,
			HomeID:   r.HomeID,
			AwayID:   r.AwayID,
		},
		Played: r.Played,
	}
	if r.Played {
		m.Score = domain.Score{Home: int(r.HomeGoals.Int32), Away: int(r.AwayGoals.Int32)}
		m.PlayedAt = r.PlayedAt.Time
	}
	return m
}

const matchSelectCols = "id, season_id, week, home_id, away_id, home_goals, away_goals, played, played_at"

func scanMatchRow(s pgx.Row) (matchRow, error) {
	var r matchRow
	err := s.Scan(&r.ID, &r.SeasonID, &r.Week, &r.HomeID, &r.AwayID,
		&r.HomeGoals, &r.AwayGoals, &r.Played, &r.PlayedAt)
	return r, err
}

// Get returns a single match or domain.ErrNotFound.
func (r *MatchRepository) Get(ctx context.Context, matchID int64) (domain.Match, error) {
	row, err := scanMatchRow(r.pool.QueryRow(ctx,
		`SELECT `+matchSelectCols+` FROM matches WHERE id=$1`, matchID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Match{}, fmt.Errorf("match %d: %w", matchID, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Match{}, fmt.Errorf("match get: %w", err)
	}
	return row.toDomain(), nil
}

// ListBySeason returns every match for a season ordered by (week, id).
func (r *MatchRepository) ListBySeason(ctx context.Context, seasonID int64) ([]domain.Match, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+matchSelectCols+` FROM matches WHERE season_id=$1 ORDER BY week, id`, seasonID)
	if err != nil {
		return nil, fmt.Errorf("matches list by season: %w", err)
	}
	defer rows.Close()
	return collectMatches(rows)
}

// ListByWeek returns the fixtures (played or not) in a single week.
func (r *MatchRepository) ListByWeek(ctx context.Context, seasonID int64, week int) ([]domain.Match, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+matchSelectCols+` FROM matches WHERE season_id=$1 AND week=$2 ORDER BY id`,
		seasonID, week)
	if err != nil {
		return nil, fmt.Errorf("matches list by week: %w", err)
	}
	defer rows.Close()
	return collectMatches(rows)
}

func collectMatches(rows pgx.Rows) ([]domain.Match, error) {
	var out []domain.Match
	for rows.Next() {
		row, err := scanMatchRow(rows)
		if err != nil {
			return nil, fmt.Errorf("matches scan: %w", err)
		}
		out = append(out, row.toDomain())
	}
	return out, rows.Err()
}

// InsertFixtures bulk inserts all plans for a season.
func (r *MatchRepository) InsertFixtures(ctx context.Context, seasonID int64, plans []domain.FixturePlan) error {
	if len(plans) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, p := range plans {
		batch.Queue(
			`INSERT INTO matches(season_id, week, home_id, away_id) VALUES($1, $2, $3, $4)`,
			seasonID, p.Week, p.HomeID, p.AwayID)
	}
	br := r.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range plans {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("insert fixture: %w", err)
		}
	}
	return nil
}

// RecordResult stores the score for an unplayed match.
func (r *MatchRepository) RecordResult(ctx context.Context, matchID int64, score domain.Score, at time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE matches SET home_goals=$1, away_goals=$2, played=true, played_at=$3
		WHERE id=$4 AND played=false`,
		score.Home, score.Away, at, matchID)
	if err != nil {
		return fmt.Errorf("record result: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return r.classifyMissingUpdate(ctx, matchID, true)
	}
	return nil
}

// OverwriteResult corrects the score of a played match. It leaves
// played_at alone so chronological consumers (the Elo replay) stay
// consistent when history is edited.
func (r *MatchRepository) OverwriteResult(ctx context.Context, matchID int64, score domain.Score) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE matches SET home_goals=$1, away_goals=$2
		WHERE id=$3 AND played=true`,
		score.Home, score.Away, matchID)
	if err != nil {
		return fmt.Errorf("overwrite result: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return r.classifyMissingUpdate(ctx, matchID, false)
	}
	return nil
}

// classifyMissingUpdate explains a "0 rows affected": either the row is
// gone or the played flag didn't match. wantUnplayed says what the
// caller required (played=false), so a played=true row means
// ErrAlreadyPlayed and a played=false row means ErrNotPlayed.
func (r *MatchRepository) classifyMissingUpdate(ctx context.Context, matchID int64, wantUnplayed bool) error {
	var played bool
	err := r.pool.QueryRow(ctx, `SELECT played FROM matches WHERE id=$1`, matchID).Scan(&played)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("match %d: %w", matchID, domain.ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("classify: %w", err)
	}
	if wantUnplayed && played {
		return fmt.Errorf("match %d: %w", matchID, domain.ErrAlreadyPlayed)
	}
	if !wantUnplayed && !played {
		return fmt.Errorf("match %d: %w", matchID, domain.ErrNotPlayed)
	}
	return fmt.Errorf("match %d: update affected no rows", matchID)
}

// DeleteResults clears every result for the season; fixtures remain.
func (r *MatchRepository) DeleteResults(ctx context.Context, seasonID int64) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE matches SET home_goals=NULL, away_goals=NULL, played=false, played_at=NULL
		WHERE season_id=$1`, seasonID)
	if err != nil {
		return fmt.Errorf("delete results: %w", err)
	}
	return nil
}

var _ domain.MatchRepository = (*MatchRepository)(nil)
