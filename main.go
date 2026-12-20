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
	"syscall"
	"time"

	"go-museion/internal/modules/auth"
	"go-museion/internal/modules/library"
	"go-museion/internal/platform/config"
	"go-museion/internal/platform/cors"
	"go-museion/internal/platform/db"
)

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

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "OK")
	})
	mux.HandleFunc("GET /health/db", dbHealth(conn, logger))

	authService := auth.NewService(conn, dialect)
	authHandler := auth.NewHandler(authService, logger)
	authHandler.Routes(mux)
	go authService.RunSessionCleanup(ctx, auth.SessionCleanupInterval, logger)

	// Any user can browse the library; only sudo can change it.
	requireSudo := func(next http.Handler) http.Handler {
		return authHandler.RequireRole(auth.RoleSudo, next)
	}
	library.NewHandler(library.NewService(conn, dialect), logger).
		Routes(mux, authHandler.RequireAuth, requireSudo)

	server := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           cors.Middleware(cfg.CORSOrigins, mux),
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
