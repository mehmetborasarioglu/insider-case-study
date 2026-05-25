CREATE TABLE IF NOT EXISTS teams (
    id           BIGSERIAL PRIMARY KEY,
    name         TEXT NOT NULL UNIQUE,
    strength     INT  NOT NULL CHECK (strength BETWEEN 1 AND 100)
);

CREATE TABLE IF NOT EXISTS seasons (
    id           BIGSERIAL PRIMARY KEY,
    name         TEXT NOT NULL,
    num_teams    INT  NOT NULL CHECK (num_teams >= 2 AND num_teams % 2 = 0),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Derived: total_weeks = 2*(num_teams - 1); total_matches = num_teams * (num_teams - 1).
-- For num_teams=4: 6 weeks, 2 matches/week, 12 matches total.

CREATE TABLE IF NOT EXISTS season_teams (
    season_id  BIGINT NOT NULL REFERENCES seasons(id) ON DELETE CASCADE,
    team_id    BIGINT NOT NULL REFERENCES teams(id),
    PRIMARY KEY (season_id, team_id)
);

CREATE TABLE IF NOT EXISTS matches (
    id          BIGSERIAL PRIMARY KEY,
    season_id   BIGINT NOT NULL REFERENCES seasons(id) ON DELETE CASCADE,
    week        INT    NOT NULL CHECK (week >= 1),
    home_id     BIGINT NOT NULL,
    away_id     BIGINT NOT NULL,
    home_goals  INT,
    away_goals  INT,
    played      BOOL   NOT NULL DEFAULT FALSE,
    played_at   TIMESTAMPTZ,
    -- played ↔ (home_goals, away_goals, played_at) all set together.
    CHECK ((played
              AND home_goals IS NOT NULL
              AND away_goals IS NOT NULL
              AND played_at IS NOT NULL)
        OR (NOT played
              AND home_goals IS NULL
              AND away_goals IS NULL
              AND played_at IS NULL)),
    CHECK (home_id <> away_id),
    -- Same pairing in same week of a season cannot be inserted twice.
    UNIQUE (season_id, week, home_id, away_id),
    -- Composite FKs guarantee both teams in a match belong to the season.
    FOREIGN KEY (season_id, home_id) REFERENCES season_teams(season_id, team_id),
    FOREIGN KEY (season_id, away_id) REFERENCES season_teams(season_id, team_id)
);

CREATE INDEX IF NOT EXISTS idx_matches_season_week   ON matches(season_id, week);
CREATE INDEX IF NOT EXISTS idx_matches_season_played ON matches(season_id, played);

CREATE TABLE IF NOT EXISTS forecast_snapshots (
    season_id   BIGINT NOT NULL REFERENCES seasons(id) ON DELETE CASCADE,
    week        INT    NOT NULL,
    team_id     BIGINT NOT NULL REFERENCES teams(id),
    probability DOUBLE PRECISION NOT NULL CHECK (probability >= 0 AND probability <= 1),
    PRIMARY KEY (season_id, week, team_id)
);
CREATE INDEX IF NOT EXISTS idx_snapshots_season_week ON forecast_snapshots(season_id, week);
