package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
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
	"go-museion/internal/platform/accesslog"
	"go-museion/internal/platform/config"
	"go-museion/internal/platform/cors"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/httpserver"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/metrics"
	"go-museion/internal/platform/migrate"
	"go-museion/internal/platform/router"
	"go-museion/internal/platform/storage"
	"go-museion/migrations"
	"go-museion/web"
)

// run starts the server and blocks until it fails or is told to stop. It
// returns errors instead of exiting, so its deferred cleanup always runs.
func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("could not load config: %w", err)
	}
	logger := accesslog.NewLogger(os.Stderr, cfg.LogJSON, cfg.LogLevel)
	slog.SetDefault(logger)

	// Cancelled on Ctrl-C or SIGTERM (docker stop): stops a running scan and
	// starts a graceful shutdown of the HTTP server.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger.InfoContext(ctx, "museion", "version", version, "commit", commit, "database", cfg.DBDriver)

	conn, dialect, err := db.Open(ctx, cfg.DBOptions())
	if err != nil {
		return fmt.Errorf("could not connect to database: %w", err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			logger.Error("could not close database", "err", err)
		}
	}()

	if err := checkMigrations(ctx, conn, dialect); err != nil {
		return err
	}

	dist, err := web.Dist()
	if err != nil {
		return fmt.Errorf("could not read the web app: %w", err)
	}
	numbers := metrics.New(version, commit)
	handler, runJobs, err := newApp(ctx, http.NewServeMux(), cfg, conn, dialect, dist, logger, numbers)
	if err != nil {
		return err
	}
	// Not cancelled by the signal but by the end of this function: after the server
	// has shut down, and before the database is closed.
	jobsCtx, stopJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer stopJobs()
	var jobs sync.WaitGroup
	jobs.Go(func() { runJobs(jobsCtx) })
	defer func() {
		stopJobs()
		jobs.Wait()
	}()

	serveErr := make(chan error, 2)
	// On a listener of its own, so that it is never published by mistake with the API.
	if cfg.MetricsAddr != "" {
		metricsServer := newServer(cfg.MetricsAddr, numbers.Handler(), logger)
		defer func() { _ = metricsServer.Close() }()
		if err := start(ctx, metricsServer, serveErr, logger, "Serving metrics"); err != nil {
			return err
		}
	}
	server := newServer(":"+cfg.Port, handler, logger)
	if err := start(ctx, server, serveErr, logger, "Starting server"); err != nil {
		return err
	}

	select {
	case err := <-serveErr:
		return fmt.Errorf("server stopped: %w", err)
	case <-ctx.Done():
		logger.Info("Shutting down")
		stop() // a second Ctrl-C now kills the process immediately
		shutdownCtx, cancel := context.WithTimeout(jobsCtx, 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "err", err)
		}
	}
	return nil
}

// checkMigrations returns an error unless the database has the migrations of this
// version. The server never migrates on its own, so that a failed migration stops an
// upgrade before the new version serves requests.
func checkMigrations(ctx context.Context, conn *sql.DB, dialect db.Dialect) error {
	migrator, err := migrate.New(conn, dialect, migrations.Files, io.Discard)
	if err != nil {
		return err
	}
	return migrator.Check(ctx)
}

func newServer(addr string, handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      httpserver.WriteTimeout,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}

// start listens on the address of server and serves in the background. What ends that
// goes to serveErr.
func start(ctx context.Context, server *http.Server, serveErr chan<- error, logger *slog.Logger, message string) error {
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp", server.Addr) //nolint:gocritic // Serve closes it
	if err != nil {
		return fmt.Errorf("could not start server: %w", err)
	}
	logger.InfoContext(ctx, message, "addr", listener.Addr().String())
	go func() { serveErr <- server.Serve(listener) }()
	return nil
}

// routerHandler is what newApp needs of http.ServeMux. The tests wrap one, to know its
// routes.
type routerHandler interface {
	router.Router
	http.Handler
}

// newApp builds the modules, registers their routes and those of the web app in dist on
// mux, and returns the handler of all. When ctx is cancelled, scans stop and no new ones
// start.
//
// runJobs runs the background jobs until its own context is cancelled, and returns once
// they have stopped. It must be called only once.
func newApp(ctx context.Context, mux routerHandler, cfg config.Config, conn *sql.DB, dialect db.Dialect, dist fs.FS, logger *slog.Logger, numbers *metrics.Metrics) (handler http.Handler, runJobs func(context.Context), err error) {
	local, err := storage.NewLocal(cfg.DataDir)
	if err != nil {
		return nil, nil, fmt.Errorf("could not open the data folder: %w", err)
	}
	// The backends that hold book files and covers. Local is active until sudo
	// picks another; files stay on the backend they were stored on.
	stores := storage.NewObservedRegistry(local, numbers.StorageError)
	numbers.ExpectStorage([]string{storage.BackendLocal, storage.BackendS3}, storage.Operations)
	// The options sudo can change at runtime. UPLOAD_MAX_MB and SCAN_INTERVAL apply
	// until sudo saves values of their own; UPLOAD_MAX_MB is also their ceiling.
	serverOptions, err := settings.NewServerOptions(ctx, conn, dialect, settings.EnvDefaults{
		UploadMaxMB:  cfg.UploadMaxMB,
		ScanInterval: cfg.ScanInterval,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("could not load the server options: %w", err)
	}
	libraryService := library.NewService(conn, dialect, stores, logger)
	if err := libraryService.BackfillSearch(ctx); err != nil {
		return nil, nil, fmt.Errorf("backfill book search: %w", err)
	}
	numbers.Sizes(cfg.DataDir, libraryService.TotalSize, logger)
	numbers.CoverJobs(libraryService.CoverJobStates, logger)
	tempDir := filepath.Join(cfg.DataDir, "tmp")
	disk := limit.NewDisk(cfg.DataDir, cfg.MinFreeDiskMB<<20)
	covers := ingest.NewCoverWorker(stores, libraryService, tempDir, disk, logger)
	ingestService, err := ingest.NewService(stores, libraryService, covers, serverOptions, ingest.Options{
		TempDir:         tempDir,
		Uploads:         limit.New(cfg.UploadMaxConcurrent, 0),
		Disk:            disk,
		MaxLibraryBytes: cfg.LibraryMaxGB << 30,
		OnImport:        numbers.Import,
		OnScan:          numbers.ScanDone,
	}, logger)
	if err != nil {
		return nil, nil, err
	}
	scanner := ingest.NewScanner(ingestService, cfg.LibraryPaths, logger)
	// Sudo picks the active backend and moves files between backends. The saved
	// choice is applied now; an S3 that cannot be reached is logged, not fatal.
	settingsService := settings.NewService(conn, dialect, stores, libraryService, disk, logger)
	if err := settingsService.Apply(ctx); err != nil {
		return nil, nil, fmt.Errorf("could not load the storage settings: %w", err)
	}

	mux.HandleFunc("GET /openapi.yaml", api.Serve)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, "OK")
	})
	mux.HandleFunc("GET /health/db", dbHealth(conn, logger))

	authService := auth.NewService(conn, dialect, serverOptions)
	authService.OnLoginFailure(numbers.LoginFailure)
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
	libraryHandler := library.NewHandler(libraryService, logger, serverOptions)
	libraryHandler.Routes(mux, authHandler.RequireLibrary, requireSudo)
	libraryHandler.ReaderRoutes(mux, authHandler.RequireReader(libraryService))
	ingest.NewHandler(ingestService, scanner, logger).Routes(mux, requireSudo)
	settings.NewHandler(settingsService, logger).Routes(mux, requireSudo)
	settings.NewServerHandler(serverOptions, authService, logger).Routes(mux, requireSudo)

	collectionsService := collections.NewService(conn, dialect, libraryService)
	collections.NewHandler(collectionsService, logger).Routes(mux, authHandler.RequireLibrary)
	readingService := reading.NewService(conn, dialect, libraryService)
	reading.NewHandler(readingService, logger).Routes(mux, authHandler.RequireLibrary)

	if err := web.Routes(mux, dist); err != nil {
		return nil, nil, fmt.Errorf("could not read the web app: %w", err)
	}

	context.AfterFunc(ctx, scanner.Stop) // at once, or the server waits for the scan

	runJobs = func(ctx context.Context) {
		var jobs sync.WaitGroup
		jobs.Go(func() { covers.Run(ctx) }) // interrupts a cover, which the next start makes
		jobs.Go(func() { authService.RunSessionCleanup(ctx, auth.SessionCleanupInterval, logger) })
		jobs.Go(func() { scanner.Run(ctx) })                        // reads the interval every minute
		jobs.Go(func() { settingsService.Run(ctx, serverOptions) }) // cancels a running move or cleanup

		<-ctx.Done()
		scanner.Stop()
		jobs.Wait()
	}
	return accesslog.Middleware(logger, numbers.Request, cors.Middleware(cfg.CORSOrigins, mux)), runJobs, nil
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
