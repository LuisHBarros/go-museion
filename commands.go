// Command go-museion serves the HTTP API. It reads its settings from the
// environment and an optional .env file (see config.Load).
//
//	server                   serve the API
//	server migrate up        apply every pending migration
//	server migrate down [N]  roll back the last N migrations, 1 by default
//	server migrate status    list the migrations
//	server healthcheck       exit 0 if the server on this machine and its database answer, or 1
//	server version           print the version, commit and build date
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"go-museion/internal/platform/config"
	"go-museion/internal/platform/migrate"
	"go-museion/migrations"
)

// Set by the build with -ldflags "-X main.version=...".
var (
	version = "dev"
	commit  = ""
	date    = ""
)

// errUsage means the command line is wrong: main prints the usage and exits 2.
var errUsage = errors.New("usage: server [migrate " + migrate.Usage + " | healthcheck | version]")

func init() {
	// A build from a git checkout without the flags still knows its commit.
	info, ok := debug.ReadBuildInfo()
	if !ok || commit != "" {
		return
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.time":
			date = s.Value
		}
	}
}

func main() {
	err := command(os.Args[1:])
	if errors.Is(err, errUsage) || errors.Is(err, migrate.ErrUsage) {
		_, _ = fmt.Fprintln(os.Stderr, errUsage)
		os.Exit(2)
	}
	if err != nil {
		slog.Error("museion failed", "err", err)
		os.Exit(1)
	}
}

// command runs the subcommand in args, or the server if there is none.
func command(args []string) error {
	if len(args) == 0 {
		return run()
	}
	switch name, args := args[0], args[1:]; {
	case name == "migrate":
		return runMigrate(args)
	case name == "healthcheck" && len(args) == 0:
		return healthcheck()
	case name == "version" && len(args) == 0:
		_, err := fmt.Printf("museion %s, commit %s, built %s\n", version, cmp.Or(commit, "unknown"), cmp.Or(date, "unknown"))
		return err
	default:
		return errUsage
	}
}

func runMigrate(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("could not load config: %w", err)
	}
	// SQLite and Postgres roll back a migration that is interrupted. MySQL cannot, so it
	// finishes the file first, and compose.yaml gives it the time.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return migrate.Run(ctx, cfg.DBOptions(), migrations.Files, os.Stdout, args)
}

// healthcheckTimeout is longer than the 2 seconds /health/db waits for the database.
const healthcheckTimeout = 4 * time.Second

// healthcheck asks the server on this machine whether it and its database work. The
// image has no shell nor curl to do it.
func healthcheck() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("could not load config: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost:"+cfg.Port+"/health/db", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, res.Body)
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: %s", res.Status)
	}
	return nil
}
