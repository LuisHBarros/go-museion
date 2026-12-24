// Command migrate applies or rolls back the SQL files in migrations/<dialect>/,
// using the same .env and database connection as the server. The server has the same
// commands, with the files built in: server migrate up.
//
//	go run ./cmd/migrate up        apply every pending migration
//	go run ./cmd/migrate down      roll back the last applied migration
//	go run ./cmd/migrate down 3    roll back the last 3
//	go run ./cmd/migrate status    list the migrations
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"go-museion/internal/platform/config"
	"go-museion/internal/platform/migrate"
)

func main() {
	dir := flag.String("dir", "migrations", "folder holding one subfolder per dialect")
	flag.Usage = func() {
		_, _ = fmt.Fprintln(os.Stderr, "usage: migrate [-dir migrations] "+migrate.Usage)
		flag.PrintDefaults()
	}
	flag.Parse()

	err := run(context.Background(), *dir, flag.Args())
	if errors.Is(err, migrate.ErrUsage) {
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	// Like the server: without it, Ctrl-C cuts a MySQL migration in half.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return migrate.Run(ctx, cfg.DBOptions(), os.DirFS(dir), os.Stderr, args)
}
