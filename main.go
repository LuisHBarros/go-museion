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

	"go-museion/internal/modules/auth"
	"go-museion/internal/modules/ingest"
	"go-museion/internal/modules/library"
	"go-museion/internal/platform/config"
	"go-museion/internal/platform/cors"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/storage"
)

// coverWorkers is how many covers are made at once. Decoding a large image takes
// a lot of memory, so it is 1 by default and at most 2.
const coverWorkers = 1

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

	// Cancelled on Ctrl-C or SIGTERM (docker stop): stops the background
	// jobs and starts a graceful shutdown of the HTTP server.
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
	defer conn.Close()

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	handler, stopJobs, err := newApp(ctx, cfg, conn, dialect, logger)
	if err != nil {
		return err
	}
	// After the server has shut down, so the last uploads get their covers, and
	// before the database is closed.
	defer stopJobs()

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
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
		}
	}
	return nil
}

// newApp builds the modules, starts their background jobs and returns the handler
// of the whole API. The jobs, and scans asked for over HTTP, stop when ctx is
// cancelled, except for the covers of books already added: stop finishes those and
// waits for every job.
func newApp(ctx context.Context, cfg config.Config, conn *sql.DB, dialect db.Dialect, logger *slog.Logger) (handler http.Handler, stop func(), err error) {
	store, err := storage.NewLocal(cfg.DataDir)
	if err != nil {
		return nil, nil, fmt.Errorf("could not open the data folder: %w", err)
	}
	libraryService := library.NewService(conn, dialect)
	covers := ingest.NewCoverQueue(store, libraryService, logger, coverWorkers)
	ingestService, err := ingest.NewService(store, libraryService, covers, ingest.Options{
		TempDir:  filepath.Join(cfg.DataDir, "tmp"),
		MaxBytes: cfg.UploadMaxMB << 20,
	}, logger)
	if err != nil {
		return nil, nil, err
	}
	scanner := ingest.NewScanner(ingestService, cfg.LibraryPaths, logger)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "OK")
	})
	mux.HandleFunc("GET /health/db", dbHealth(conn, logger))

	authService := auth.NewService(conn, dialect)
	authHandler := auth.NewHandler(authService, logger)
	authHandler.Routes(mux)

	// Any user can browse the library; only sudo can change it.
	requireSudo := func(next http.Handler) http.Handler {
		return authHandler.RequireRole(auth.RoleSudo, next)
	}
	library.NewHandler(libraryService, logger).Routes(mux, authHandler.RequireAuth, requireSudo)
	ingest.NewHandler(ingestService, scanner, logger).Routes(mux, requireSudo)

	jobsCtx, stopJobs := context.WithCancel(ctx)
	coversCtx, stopCovers := context.WithCancel(context.WithoutCancel(ctx))
	var jobs, coverJobs sync.WaitGroup
	jobs.Go(func() { authService.RunSessionCleanup(jobsCtx, auth.SessionCleanupInterval, logger) })
	jobs.Go(func() { scanner.Run(jobsCtx, cfg.ScanInterval) })
	coverJobs.Go(func() { covers.Run(coversCtx) })
	context.AfterFunc(jobsCtx, scanner.Stop) // at once, or the server waits for the scan
	stop = func() {
		stopJobs()
		scanner.Stop()
		jobs.Wait()
		stopCovers() // only now that no scan adds more
		coverJobs.Wait()
	}
	return cors.Middleware(cfg.CORSOrigins, mux), stop, nil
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
		fmt.Fprintln(w, "OK")
	}
}
