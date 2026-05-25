// Command api runs the Insider League Simulator HTTP server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
	"github.com/mehmetborasarioglu/insider-case-study/internal/httpx"
	"github.com/mehmetborasarioglu/insider-case-study/internal/league"
	"github.com/mehmetborasarioglu/insider-case-study/internal/predictor"
	"github.com/mehmetborasarioglu/insider-case-study/internal/scheduler"
	"github.com/mehmetborasarioglu/insider-case-study/internal/storage/cache"
	"github.com/mehmetborasarioglu/insider-case-study/internal/storage/postgres"
	"github.com/mehmetborasarioglu/insider-case-study/internal/webui"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL not set")
	}
	addr := ":" + envOr("PORT", "8080")
	pairName := envOr("PREDICTOR_PAIR", "dixoncoles-montecarlo")

	// Bound startup so a flaky DB never wedges the container forever.
	startCtx, cancelStart := context.WithTimeout(ctx, 15*time.Second)
	defer cancelStart()
	pool, err := postgres.New(startCtx, dsn)
	if err != nil {
		return fmt.Errorf("postgres: %w", err)
	}
	defer pool.Close()
	logger.Info("postgres connected")

	// Teams and seasons never change after a season is created, so the
	// cache wrappers spare us repeat round trips for the same data.
	teamsRepo := cache.NewTeams(postgres.NewTeamRepository(pool))
	seasonsRepo := cache.NewSeasons(postgres.NewSeasonRepository(pool))
	matchesRepo := postgres.NewMatchRepository(pool)
	snapsRepo := postgres.NewSnapshotRepository(pool)

	scorer := league.PremierScorer{}
	sorter := league.PremierSorter{}
	sched := scheduler.New()

	matchPredictor, champPredictor, err := selectPredictors(pairName, scorer, sorter)
	if err != nil {
		return err
	}
	logger.Info("predictor pair", "name", pairName)

	svc := league.New(league.Deps{
		Teams:     teamsRepo,
		Matches:   matchesRepo,
		Seasons:   seasonsRepo,
		Snapshots: snapsRepo,
		Scheduler: sched,
		Predictor: matchPredictor,
		Champion:  champPredictor,
		Scorer:    scorer,
		Sorter:    sorter,
		Clock:     time.Now,
		Logger:    logger,
	})

	// Seed the canonical Mini Premier League if it isn't there yet.
	// Public POST /seasons is not exposed, so this is the only place a
	// league is created. The advisory lock serializes seeding so two
	// instances booting at once (e.g. during a rolling deploy) can't
	// both insert it.
	if err := postgres.WithAdvisoryLock(startCtx, pool, seedLockKey, func(ctx context.Context) error {
		return ensureDemoLeague(ctx, svc, teamsRepo, logger)
	}); err != nil {
		return fmt.Errorf("seed league: %w", err)
	}

	uiHandler, err := webui.Handler()
	if err != nil {
		return fmt.Errorf("ui: %w", err)
	}

	mux := http.NewServeMux()
	httpx.Register(mux, svc, teamsRepo, seasonsRepo, uiHandler)

	srv := &http.Server{
		Addr:              addr,
		Handler:           httpx.WithMiddleware(mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		return fmt.Errorf("listen: %w", err)
	}

	// Give in flight requests a few seconds to finish before yanking the
	// listener out from under them.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	logger.Info("clean shutdown")
	return nil
}

// selectPredictors wires up the match and championship predictors named
// by PREDICTOR_PAIR:
//
//	dixoncoles-montecarlo   (default) Dixon-Coles bivariate Poisson for
//	                        live matches and the same instance under
//	                        Monte Carlo for forecasts, so the two agree.
//	                        Attack/defense seeded from real PL 2024-25 data.
//	elo-montecarlo          WeightedRandom live, EloMonteCarlo forecasts
//	                        from a ClubElo snapshot replayed match by match.
//	weighted-montecarlo     WeightedRandom plus MonteCarlo.
//	strength-deterministic  StrengthRatio plus DeterministicProjection.
//
// MC_SIMULATIONS overrides the sample count (default 1000, capped 100k).
func selectPredictors(name string, scorer domain.Scorer, sorter domain.TableSorter) (domain.MatchPredictor, domain.ChampionshipPredictor, error) {
	seed := uint64(time.Now().UnixNano())
	switch name {
	case "strength-deterministic":
		mp := predictor.DefaultStrengthRatio()
		return mp, predictor.NewDeterministicProjection(mp, scorer, sorter), nil
	case "weighted-montecarlo":
		mp := predictor.DefaultWeighted(seed)
		return mp, predictor.NewMonteCarlo(mp, scorer, sorter, monteCarloSims(), seed), nil
	case "elo-montecarlo":
		mp := predictor.DefaultWeighted(seed)
		return mp, predictor.NewEloMonteCarlo(predictor.DefaultEloConfig(), scorer, sorter, monteCarloSims(), seed), nil
	case "dixoncoles-montecarlo":
		mp := predictor.DefaultDixonColes(seed)
		return mp, predictor.NewMonteCarlo(mp, scorer, sorter, monteCarloSims(), seed), nil
	default:
		return nil, nil, fmt.Errorf("unknown PREDICTOR_PAIR=%q", name)
	}
}

// monteCarloSims reads the simulation count from MC_SIMULATIONS, with
// a sensible default and an upper bound to keep cold start cheap.
func monteCarloSims() int {
	const (
		defaultSims = 1000
		maxSims     = 100_000
	)
	if v := os.Getenv("MC_SIMULATIONS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= maxSims {
			return n
		}
	}
	return defaultSims
}

// demoLeagueName is the single season the UI bootstraps against.
// Seeding it server-side means it always exists on a fresh database,
// so there's no need for a public create-season endpoint.
const demoLeagueName = "Mini Premier League"

// seedLockKey is the advisory lock that serializes demo-league seeding
// across instances. Arbitrary, just distinct from the migration key.
const seedLockKey = int64(0x5EED)

// demoTeamNames are the four clubs the case study runs on. The order
// also fixes the team_ids order CreateSeason hands the scheduler.
var demoTeamNames = []string{"Arsenal", "Manchester City", "Liverpool", "Chelsea"}

// ensureDemoLeague creates the Mini Premier League unless it already
// exists. Idempotent. It looks the demo teams up by name, so extra
// teams from a future seed don't get pulled in.
func ensureDemoLeague(ctx context.Context, svc *league.Service, teams domain.TeamRepository, logger *slog.Logger) error {
	existing, err := svc.ListSeasons(ctx)
	if err != nil {
		return fmt.Errorf("list seasons: %w", err)
	}
	for _, s := range existing {
		if s.Name == demoLeagueName {
			logger.Info("demo league already present", "season_id", s.ID, "name", s.Name)
			return nil
		}
	}

	all, err := teams.List(ctx)
	if err != nil {
		return fmt.Errorf("list teams: %w", err)
	}
	byName := make(map[string]domain.Team, len(all))
	for _, t := range all {
		byName[t.Name] = t
	}
	ids := make([]int64, 0, len(demoTeamNames))
	missing := []string{}
	for _, name := range demoTeamNames {
		if t, ok := byName[name]; ok {
			ids = append(ids, t.ID)
		} else {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("demo league seed: missing teams %v (run `make seed` first)", missing)
	}

	created, err := svc.CreateSeason(ctx, demoLeagueName, ids)
	if err != nil {
		return fmt.Errorf("create demo league: %w", err)
	}
	logger.Info("demo league seeded", "season_id", created.ID, "name", created.Name, "team_ids", ids)
	return nil
}

// envOr returns the environment variable value or a fallback when unset.
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
