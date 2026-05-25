# Insider Case Study: Football League Simulator

A Premier-League-style season simulator in Go. Match outcomes and championship probabilities come from pluggable prediction algorithms sitting behind small **consumer-defined interfaces**, with plain SQL via `pgx/v5`, an embedded single-page UI, and a Cloud Run deployment.

It reproduces the screens from the case-study brief: **League Table + Match Results + Championship Predictions** for each week, driven by **Play Next Week / Play All / Edit / Reset** controls.

**Live demo:** https://insider-api-sareqt73oa-ey.a.run.app (UI at `/`, API docs at `/docs`)

---

## Run it locally

The only runtime dependency is Postgres. The quickest path runs Postgres in
Docker and the app on the host with `go run`. The app handles its own schema:
it runs the embedded migrations on boot and seeds the "Mini Premier League"
once the teams exist.

### With Docker (recommended)

**Prerequisites:** Docker Desktop running, and Go 1.22+ (the module targets
1.26). Nothing else; you don't need a host Postgres or `psql`.

```bash
# 1. Start Postgres in a container (host port 5433 -> container 5432).
#    5433 is deliberate, so it won't clash with a Postgres already on 5432.
make db-up

# 2. Seed the four demo teams. Runs psql inside the container, so you
#    don't need psql on the host. (`make seed` does the same via a host
#    psql if you have one.)
make seed-docker

# 3. Run the API. Uses the Makefile's default DATABASE_URL
#    (postgres://insider:insider@localhost:5433/insider) and PORT 8080.
make run
```

Then, in another shell:

```bash
curl http://localhost:8080/health        # {"ok":true}
open  http://localhost:8080               # the UI
open  http://localhost:8080/docs          # Swagger UI
```

Try the API directly:

```bash
SID=$(curl -s localhost:8080/api/v1/seasons | python3 -c \
  'import sys,json; print(next(s["id"] for s in json.load(sys.stdin) if s["name"]=="Mini Premier League"))')
curl -X POST localhost:8080/api/v1/seasons/$SID/play-week    # play a week
curl       localhost:8080/api/v1/seasons/$SID/snapshot       # table + matches + forecast
curl -X POST localhost:8080/api/v1/seasons/$SID/reset        # start over
```

Stop and clean up when done (the `-v` drops the Postgres volume so the next
`db-up` starts fresh):

```bash
make db-down                              # stop the container (keeps data)
docker compose -f deploy/docker-compose.yaml down -v   # also wipe the volume
```

**Troubleshooting**

- *Cannot connect to the Docker daemon*: Docker Desktop isn't running. Start it (`open -a Docker`) and retry.
- *Port 5433 (or 8080) already in use*: stop the other process, or override (`make run PORT=8081`, or edit the host port in `deploy/docker-compose.yaml`).
- *"missing teams" on startup*: run `make seed-docker` before `make run`; the league can't seed without its teams.

### Without Docker

If you already run Postgres on the host:

```bash
createdb insider
export DATABASE_URL='postgres:///insider?sslmode=disable'
psql "$DATABASE_URL" -f scripts/seed.sql
make run
```

---

## Architecture

```
Transport (internal/httpx)   JSON over net/http (Go 1.22+ ServeMux), middleware, error mapping
      |
Service   (internal/league)  orchestration, per-season locking, snapshot/forecast logic
      |
Domain    (internal/domain)  Team / Match / Forecast + every interface, depends only on stdlib
      |
      |-- Predictors (internal/predictor)   DixonColes · MonteCarlo · EloMonteCarlo
      |                                      WeightedRandom · StrengthRatio · DeterministicProjection
      |-- Storage    (internal/storage)     pgx/v5 repos + embedded SQL migrations, in-memory cache decorators
      |-- Scheduler  (internal/scheduler)   double round-robin via the circle method
      |-- Web UI     (internal/webui)       //go:embed single-page app
```

Dependencies point inward. `domain` imports only the standard library and owns every interface; the adapters implement those interfaces and are wired together in `cmd/api`. Each interface is defined where it is **consumed**, each constructor **takes interfaces and returns a concrete type**, and each implementation is anchored with a compile-time `var _ Interface = (*Type)(nil)` check.

The plug-in contract lives in `internal/domain/interfaces.go`:

```go
type MatchPredictor interface {
    PredictMatch(ctx context.Context, home, away Team) (MatchResult, error)
}

type ChampionshipPredictor interface {
    PredictChampionship(ctx context.Context, state SeasonState) (ChampionshipForecast, error)
}
```

Adding an algorithm is one constructor, a `var _` anchor, and a case in `cmd/api/main.go::selectPredictors`.

---

## Concurrency and correctness

A few decisions worth calling out, since they are where the subtle bugs live:

- **Per-season locking.** `PlayWeek`, `PlayAll`, `EditMatch`, and `ResetSeason` serialize on a per-season mutex, so concurrent mutations to one season can't interleave. The locks are ref-counted and reclaimed when idle, so the map can't grow without bound. In-memory locking is enough at a single instance; a multi-pod deploy would swap in `pg_advisory_xact_lock` keyed by season.
- **Reproducible Monte Carlo.** Each simulation owns an RNG seeded from `(baseSeed, simulationIndex)`, so a forecast is reproducible from its seed regardless of how the goroutines interleave, and the simulations sample without contending on a shared lock.
- **Race-safe seeding.** Demo-league seeding runs under a Postgres advisory lock, so two instances booting at once (a rolling deploy) can't both insert the league.
- **Caching.** The team and season repos are wrapped with in-memory caches (the data never changes once created). A `singleflight.Group` collapses a burst of cold-start callers into one query, and reads hand back defensive copies so a caller that sorts or appends can't corrupt the shared cache.
- **No stale reads.** `/snapshot` and `/forecast` are served `Cache-Control: no-store`. Their URLs are stable but their bodies change on edit/reset/replay, so caching them would make the UI show pre-mutation data.

---

## API

JSON over HTTP. Browse it via the embedded UI at `/`, the live Swagger UI at `/docs`, the OpenAPI spec at `api/openapi.yaml`, or the Postman collection at `api/insider.postman_collection.json`.

| Method | Path | Purpose |
|---|---|---|
| `GET`  | `/health` | Liveness (named `/health` because Google Front End intercepts `/healthz` on Cloud Run) |
| `GET`  | `/api/v1/teams` | List teams |
| `GET`  | `/api/v1/seasons` | List every season, newest first |
| `GET`  | `/api/v1/seasons/{id}` | Season metadata + current week |
| `GET`  | `/api/v1/seasons/{id}/table` | Current standings |
| `GET`  | `/api/v1/seasons/{id}/matches?week=N` | Matches for a week (or all weeks if omitted) |
| `POST` | `/api/v1/seasons/{id}/play-week` | Play the next unfinished week |
| `POST` | `/api/v1/seasons/{id}/play-all` | Play every remaining week |
| `POST` | `/api/v1/seasons/{id}/reset` | Clear results + snapshots; fixtures remain |
| `PUT`  | `/api/v1/seasons/{id}/matches/{matchId}` | Overwrite a played score (recomputes affected snapshots) |
| `GET`  | `/api/v1/seasons/{id}/forecast` | Live championship forecast |
| `GET`  | `/api/v1/seasons/{id}/forecast?week=N` | Stored forecast snapshot at the end of week N |
| `GET`  | `/api/v1/seasons/{id}/snapshot?week=N` | Table + matches + forecast for one week, in one call |

There is **no create-season endpoint**: the demo runs a single league seeded at startup, so a public `POST /seasons` would only let reviewers create stray seasons the UI can't route to.

Errors share one envelope:

```json
{ "error": "must be even and at least 2", "code": "invalid_input", "field": "team_ids" }
```

`error` is the human message, `code` is a stable token to switch on, and `field` names the offending input when there is one. Status codes: `400` invalid input, `404` not found, `409` conflict (season complete, match already played, match not yet played). Every response carries an `X-Request-Id`.

---

## How a snapshot is built

`/snapshot` is the endpoint the UI leans on; it returns the whole view in one round trip:

- The service loads season, matches, and teams in parallel (one round trip of latency, not three).
- Standings are computed **as of the requested week**, clamped to the latest played week, so a current or future view still shows a real table rather than an empty one. That same "as-of" state is reused for the live forecast, so the table and prediction panels always agree.
- The forecast prefers the **stored snapshot** saved when that past week was played. Playing a week saves a snapshot; editing a result re-runs `reSnapshotFrom`, which rewrites the snapshots from the edited week forward so history stays consistent.

---

## Predictor pairs

`PREDICTOR_PAIR` selects the active match + championship pair at startup:

| Value | Match algorithm | Championship algorithm |
|---|---|---|
| `dixoncoles-montecarlo` (default) | `DixonColes`: bivariate Poisson with low-score correction, per-team attack/defense from real PL 2024-25 data | `MonteCarlo` driven by the same `DixonColes` instance |
| `elo-montecarlo` | `WeightedRandom`: strength-weighted outcome + sampled scoreline | `EloMonteCarlo`: derives Elo ratings (seeded from a ClubElo snapshot) from played history, runs N Monte Carlo seasons through them |
| `weighted-montecarlo` | `WeightedRandom` | `MonteCarlo`: N parallel simulations (default 1,000, override with `MC_SIMULATIONS`, capped at 100k), tallied as each team's title share |
| `strength-deterministic` | `StrengthRatio`: closed-form score from strengths | `DeterministicProjection`: plays the remaining fixtures once, gives 1.0 to the projected winner |

### About `dixoncoles-montecarlo`

The bivariate Poisson goal model with the Dixon-Coles low-score correction is the textbook approach to football scores (Dixon and Coles, 1997). Goals come from two Poissons whose rates depend on per-team attack and defense plus a multiplicative home edge:

```
lambda_home = base * attack[home] * defense[away] * home_adv
lambda_away = base * attack[away] * defense[home]
```

Independent Poissons under-predict 0-0, 1-0, 0-1, and 1-1. The Dixon-Coles tau correction reweights exactly those four cells toward observed PL frequencies, with one correlation parameter `rho` (default `-0.08`, in line with published fits).

Attack and defense come from a table in `internal/predictor/dixoncoles.go`, derived from **actual Premier League 2024-25 goal totals** (Wikipedia final table, league mean 1.467 goals per team per match):

```
attack  = (GF / 38) / 1.467     league-relative scoring rate
defense = (GA / 38) / 1.467     league-relative conceding rate
```

So Arsenal's `0.610` defense means they conceded 39% fewer goals than average, while Liverpool's `1.542` attack means they scored 54% more. Attack and defense are **independent**: Arsenal had the best defense but only mid-pack attack, which a symmetric `defense = 1/attack` model would miss. Teams without real data fall back to an exponential of their single `Strength` value, so synthetic rosters still work. The same instance drives both live scores and the Monte Carlo forecast, so the two stay internally consistent.

### About `elo-montecarlo`

Ratings start from a hard-coded [ClubElo](http://clubelo.com) snapshot captured 2026-05-25 (Arsenal 2062, Manchester City 1981, Liverpool 1913, Chelsea 1840), with a strength-derived fallback for unknown teams. After each played match the standard update is applied (`delta = K * (actual - expected)`, K=20, home edge 65 rating points), replayed in chronological order, so the forecast after Play Week N reflects ratings learned from those N weeks.

This is honest online learning over the play history. It is not a prediction of real Premier League outcomes: the substrate is the simulator's own results, not real fixtures. The value is the algorithm plus a data-derived seed rather than arbitrary numbers.

---

## SQL schema

`internal/storage/postgres/migrations/0001_init.sql`, embedded with `//go:embed` and applied on startup under a `pg_advisory_xact_lock` so concurrent boots can't race.

Tables: `teams`, `seasons`, `season_teams`, `matches`, `forecast_snapshots`. The schema enforces domain invariants in the database, not just the app:

- A composite `played` to `(goals, played_at)` `CHECK` keeps the played state consistent.
- `UNIQUE (season_id, week, home_id, away_id)` rejects duplicate fixtures.
- Composite FKs `(season_id, home_id|away_id) REFERENCES season_teams` mean a match can never reference a team outside its season.

The storage adapter owns the NULL to zero-value conversion via a `matchRow` struct (`pgtype.Int4` / `pgtype.Timestamptz`), so `domain.Match` stays plain.

---

## Testing

```bash
make test            # unit tests + race detector, no Postgres needed
make lint            # golangci-lint (skipped if not installed)
make db-up
make test-int        # integration tests against a real Postgres in Docker
```

Coverage:

- `internal/scheduler`: structural checks for n in {2, 4, 6, 8}.
- `internal/league`: `PremierScorer`, `PremierSorter` (including the group-based head-to-head and a cyclic-tie case), `computeStandings`, per-season lock reclamation, and full `Service` use-case coverage via fakes and scripted predictors.
- `internal/predictor`: golden tests for the deterministic predictor; distribution and `-race` checks for the stochastic ones; Monte Carlo sum-to-one, deterministic-inner, error propagation, no-input-mutation, and reproducibility under parallelism.
- `internal/storage/cache`: caching, defensive copies, singleflight dedup, and the list-bypass behaviour.
- `internal/httpx`: `httptest` coverage of every endpoint including the 404/409 edges and the `no-store` cache headers.
- `internal/storage/postgres`: integration tests (build tag `integration`) against a live Postgres, exercising every repository method.

---

## Deploy: Google Cloud Run

Default: **Cloud Run + Neon serverless Postgres**. Cloud SQL is an alternative below.

### One-time setup

```bash
export PROJECT_ID=your-gcp-project
./deploy/cloudrun/setup.sh         # enables APIs, creates the Artifact Registry repo
```

### Provision Postgres on Neon

1. Create a project + database named `insider` at <https://neon.tech>.
2. Copy the pooled connection string (`postgres://USER:PWD@ep-...neon.tech/insider?sslmode=require`).
3. Optionally apply the schema and seed (the app also migrates and seeds on boot):
   ```bash
   psql "$DATABASE_URL" -f internal/storage/postgres/migrations/0001_init.sql
   psql "$DATABASE_URL" -f scripts/seed.sql
   ```

### Deploy

```bash
export PROJECT_ID=your-gcp-project
export DATABASE_URL='postgres://USER:PWD@ep-...neon.tech/insider?sslmode=require'
export PREDICTOR_PAIR=dixoncoles-montecarlo   # or elo-montecarlo, weighted-montecarlo, strength-deterministic
./deploy/cloudrun/deploy.sh
```

The script builds with Cloud Build, pushes to Artifact Registry, and deploys with `--max-instances=1`.

### Alternative: Cloud SQL

```bash
gcloud sql instances create insider-pg \
    --database-version=POSTGRES_16 --tier=db-f1-micro --region=us-central1
gcloud sql databases create insider --instance=insider-pg

export DATABASE_URL='postgres://USER:PWD@/insider?host=/cloudsql/'"$PROJECT_ID"':us-central1:insider-pg'
gcloud run deploy insider-api \
    --image=... \
    --add-cloudsql-instances=$PROJECT_ID:us-central1:insider-pg \
    --set-env-vars="DATABASE_URL=$DATABASE_URL,PREDICTOR_PAIR=$PREDICTOR_PAIR" \
    --region=us-central1 --allow-unauthenticated --port=8080 \
    --min-instances=0 --max-instances=1
```

---

## Security note

This is a public demo for a trusted reviewer audience. Three intentional choices:

1. **`--allow-unauthenticated`.** Anyone with the URL can hit the mutating endpoints. Add an API key or IAM auth before reusing this for anything real.
2. **`DATABASE_URL` as an env var.** The connection string is visible to anyone with Cloud Run viewer access. The production move is Secret Manager: `--set-secrets=DATABASE_URL=insider-db-url:latest`.
3. **`RealIP` trusts `X-Forwarded-For`/`X-Real-IP`.** Safe behind Cloud Run, which overwrites both headers; it would let clients spoof log IPs behind anything else. See `internal/httpx/middleware.go`.

The app does ship hardening worth noting: a security-header middleware (HSTS, CSP, nosniff, frame-deny), a 1 MiB request-body cap, unknown-field rejection on JSON, and `http.Server` read/write timeouts.

---

## Make targets

```
make help            # list all targets
make build           # binary -> bin/api
make check           # type-check every package
make test            # unit tests + race detector
make test-int        # integration tests (need `make db-up`)
make lint            # golangci-lint (no-op if not installed)
make vuln            # govulncheck dependency scan
make run             # run locally against DATABASE_URL
make db-up / db-down # Postgres in docker-compose
make seed            # insert the four demo teams
make docker-build    # build the container image locally
make deploy-setup    # one-time GCP setup (needs PROJECT_ID)
make deploy          # build/push/deploy to Cloud Run (needs PROJECT_ID + DATABASE_URL)
make logs            # tail Cloud Run logs
```

---

## Project layout

```
cmd/api/                      # binary entrypoint, wiring, predictor selection
internal/domain/              # types + interfaces + sentinel errors (no external deps)
internal/league/              # service: orchestration, scorer, sorter, snapshot logic
internal/scheduler/           # round-robin fixture generator
internal/predictor/           # MatchPredictor + ChampionshipPredictor implementations
internal/storage/postgres/    # pgx repos + embedded SQL migrations
internal/storage/cache/       # in-memory decorators over the team and season repos
internal/httpx/               # net/http handlers, middleware, error translation
internal/webui/               # //go:embed-served single-page UI
api/                          # openapi.yaml (symlink) + Postman collection
deploy/                       # Dockerfile + docker-compose + Cloud Run scripts
scripts/                      # seed.sql
```
