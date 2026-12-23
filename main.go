// Command go-museion serves the HTTP API. It reads its settings from the
// environment and an optional .env file (see config.Load).
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"go-museion/api"
	"go-museion/internal/modules/auth"
	"go-museion/internal/modules/collections"
	"go-museion/internal/modules/ingest"
	"go-museion/internal/modules/library"
	"go-museion/internal/modules/reading"
	"go-museion/internal/modules/settings"
	"go-museion/internal/platform/config"
	"go-museion/internal/platform/cors"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/router"
	"go-museion/internal/platform/storage"
	"go-museion/web"
)

// coverWorkers is how many covers are made at once. Decoding a large image takes
// a lot of memory, so it is 1 by default and at most 2.
const coverWorkers = 1

// webPattern is for what no route of the API takes: the pages and files of the web app.
const webPattern = "GET /"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// run starts the server and blocks until it fails or is told to stop. It
// returns errors instead of exiting, so its deferred cleanup always runs.
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("could not load config: %w", err)
	}

	// Cancelled on Ctrl-C or SIGTERM (docker stop): stops a running scan and
	// starts a graceful shutdown of the HTTP server.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	conn, dialect, err := db.Open(ctx, db.Options{
		Driver:   cfg.DBDriver,
		Host:     cfg.DBHost,
		Port:     cfg.DBPort,
		Name:     cfg.DBName,
		User:     cfg.DBUser,
		Password: cfg.DBPassword,
	})
	if err != nil {
		return fmt.Errorf("could not connect to database: %w", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			log.Printf("could not close database: %v", err)
		}
	}()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	handler, runJobs, err := newApp(ctx, http.NewServeMux(), cfg, conn, dialect, logger)
	if err != nil {
		return err
	}
	// Not cancelled by the signal but by the end of this function: after the server
	// has shut down, so the last uploads get their covers, and before the database
	// is closed.
	jobsCtx, stopJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer stopJobs()
	var jobs sync.WaitGroup
	jobs.Go(func() { runJobs(jobsCtx) })
	defer func() {
		stopJobs()
		jobs.Wait()
	}()

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Println("Starting server on " + server.Addr + " (" + string(dialect) + ")")
		serveErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("could not start server: %w", err)
		}
	case <-ctx.Done():
		log.Println("Shutting down")
		stop() // a second Ctrl-C now kills the process immediately
		shutdownCtx, cancel := context.WithTimeout(jobsCtx, 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
		}
	}
	return nil
}

// routerHandler is what newApp needs of http.ServeMux. The tests wrap one, to know its
// routes.
type routerHandler interface {
	router.Router
	http.Handler
}

// newApp builds the modules, registers their routes on mux and returns the handler of
// the whole API. When ctx is cancelled, scans stop and no new ones start.
//
// runJobs runs the background jobs until its own context is cancelled. It then
// finishes the covers of the books already added, so cancel it after the server has
// shut down. It must be called only once.
func newApp(ctx context.Context, mux routerHandler, cfg config.Config, conn *sql.DB, dialect db.Dialect, logger *slog.Logger) (handler http.Handler, runJobs func(context.Context), err error) {
	local, err := storage.NewLocal(cfg.DataDir)
	if err != nil {
		return nil, nil, fmt.Errorf("could not open the data folder: %w", err)
	}
	// The backends that hold book files and covers. Local is active until sudo
	// picks another; files stay on the backend they were stored on.
	stores := storage.NewRegistry(local)
	// The options sudo can change at runtime. UPLOAD_MAX_MB and SCAN_INTERVAL apply
	// until sudo saves values of their own; UPLOAD_MAX_MB is also their ceiling.
	serverOptions, err := settings.NewServerOptions(ctx, conn, dialect, settings.EnvDefaults{
		UploadMaxMB:  cfg.UploadMaxMB,
		ScanInterval: cfg.ScanInterval,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("could not load the server options: %w", err)
	}
	libraryService := library.NewService(conn, dialect, stores)
	if err := libraryService.BackfillSearch(ctx); err != nil {
		return nil, nil, fmt.Errorf("backfill book search: %w", err)
	}
	covers := ingest.NewCoverQueue(stores, libraryService, logger, coverWorkers)
	ingestService, err := ingest.NewService(stores, libraryService, covers, serverOptions, ingest.Options{
		TempDir: filepath.Join(cfg.DataDir, "tmp"),
	}, logger)
	if err != nil {
		return nil, nil, err
	}
	scanner := ingest.NewScanner(ingestService, cfg.LibraryPaths, logger)
	// Sudo picks the active backend and moves files between backends. The saved
	// choice is applied now; an S3 that cannot be reached is logged, not fatal.
	settingsService := settings.NewService(conn, dialect, stores, libraryService, logger)
	if err := settingsService.Apply(ctx); err != nil {
		return nil, nil, fmt.Errorf("could not load the storage settings: %w", err)
	}

	mux.HandleFunc("GET /openapi.yaml", api.Serve)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, "OK")
	})
	mux.HandleFunc("GET /health/db", dbHealth(conn, logger))

	authService := auth.NewService(conn, dialect, serverOptions)
	if err := authService.InitSetupToken(ctx, cfg.SetupToken, logger); err != nil {
		return nil, nil, fmt.Errorf("initialize the setup token: %w", err)
	}
	authHandler := auth.NewHandler(authService, logger, cfg.TrustedProxies...)
	authHandler.Routes(mux)

	// Any user can browse the library; only sudo can change it.
	requireSudo := func(next http.Handler) http.Handler {
		return authHandler.RequireRole(auth.RoleSudo, next)
	}
	if err := authService.InitReaderKey(ctx); err != nil {
		return nil, nil, fmt.Errorf("initialize reader links: %w", err)
	}
	libraryHandler := library.NewHandler(libraryService, logger)
	libraryHandler.Routes(mux, authHandler.RequireLibrary, requireSudo)
	libraryHandler.ReaderRoutes(mux, authHandler.RequireReader(libraryService))
	ingest.NewHandler(ingestService, scanner, logger).Routes(mux, requireSudo)
	settings.NewHandler(settingsService, logger).Routes(mux, requireSudo)
	settings.NewServerHandler(serverOptions, authService, logger).Routes(mux, requireSudo)

	collectionsService := collections.NewService(conn, dialect, libraryService)
	collections.NewHandler(collectionsService, logger).Routes(mux, authHandler.RequireLibrary)
	readingService := reading.NewService(conn, dialect, libraryService)
	reading.NewHandler(readingService, logger).Routes(mux, authHandler.RequireLibrary)

	app, err := web.Handler()
	if err != nil {
		return nil, nil, fmt.Errorf("could not read the web app: %w", err)
	}
	if app != nil {
		mux.Handle(webPattern, app)
	}

	context.AfterFunc(ctx, scanner.Stop) // at once, or the server waits for the scan

	runJobs = func(ctx context.Context) {
		coversCtx, stopCovers := context.WithCancel(context.WithoutCancel(ctx))
		defer stopCovers()
		var coverJobs, jobs sync.WaitGroup
		coverJobs.Go(func() { covers.Run(coversCtx) })
		jobs.Go(func() { authService.RunSessionCleanup(ctx, auth.SessionCleanupInterval, logger) })
		jobs.Go(func() { scanner.Run(ctx) })         // reads the interval every minute
		jobs.Go(func() { settingsService.Run(ctx) }) // cancels a running move

		<-ctx.Done()
		scanner.Stop()
		jobs.Wait()
		stopCovers() // only now that no scan adds more
		coverJobs.Wait()
	}
	return cors.Middleware(cfg.CORSOrigins, mux), runJobs, nil
}

// dbHealth answers 200 when the database responds to a ping within 2 seconds,
// 503 otherwise. The route is public, so the cause is logged, not returned.
func dbHealth(conn *sql.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := conn.PingContext(ctx); err != nil {
			logger.ErrorContext(r.Context(), "database health check failed", "err", err)
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprintln(w, "OK")
	}
}
