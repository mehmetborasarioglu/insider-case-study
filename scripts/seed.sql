-- Seed the four default Premier League teams used by the case study.
-- Idempotent and refreshable: re-running this script upserts strength
-- values so the DB stays in sync with whatever ClubElo snapshot the
-- seeds were last derived from.
--
-- Strength derivation (data driven, not gut feel):
--
--   1. Pulled the ClubElo snapshot on 2026-05-25 for every team in
--      England's top flight via http://api.clubelo.com/2026-05-25.
--   2. Min-max normalised each PL team's Elo onto a Strength scale
--      bounded at 50..95 (the floor 50 reflects "any PL side is
--      already a top tier club globally", the ceiling 95 leaves the
--      model formulas headroom and avoids edge cases at exactly 100).
--
--      Strength = round(50 + (Elo - 1666.31) / 396.20 * 45)
--      where 1666.31 = lowest PL Elo (Burnley) and 396.20 is the
--      Elo range across all 20 clubs on the snapshot date.
--
--   3. The resulting integers reflect each team's position in the
--      current PL distribution rather than absolute world ranking.
--
--   ClubElo on 2026-05-25  =>  Strength
--     Arsenal       2062.51       95
--     Man City      1980.94       86
--     Liverpool     1913.30       78
--     Chelsea       1840.20       70
--
-- To refresh: pull http://api.clubelo.com/YYYY-MM-DD, filter for
-- ENG Level 1, recompute with the formula above. The hard-coded Elo
-- seeds inside internal/predictor/elo.go should be refreshed in the
-- same pass so all predictors stay consistent.
INSERT INTO teams (name, strength) VALUES
    ('Arsenal',         95),
    ('Manchester City', 86),
    ('Liverpool',       78),
    ('Chelsea',         70)
ON CONFLICT (name) DO UPDATE SET strength = EXCLUDED.strength;
