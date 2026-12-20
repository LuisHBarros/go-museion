// Command migrate applies or rolls back the SQL files in migrations/<dialect>/,
// using the same .env and database connection as the server.
//
//	go run ./cmd/migrate up        apply every pending migration
//	go run ./cmd/migrate down      roll back the last applied migration
//	go run ./cmd/migrate down 3    roll back the last 3
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"go-museion/internal/platform/config"
	"go-museion/internal/platform/db"
)

type migration struct {
	version  int64
	name     string
	up, down string // file paths; down may be empty
}

// errUsage means the command line was wrong: main prints the usage and exits 2.
var errUsage = errors.New("usage")

func main() {
	dir := flag.String("dir", "migrations", "folder holding one subfolder per dialect")
	flag.Usage = func() {
		_, err := fmt.Fprintln(os.Stderr, "usage: migrate [-dir migrations] up | down [N]")
		if err != nil {
			return
		}
		flag.PrintDefaults()
	}
	flag.Parse()

	err := run(context.Background(), *dir, flag.Args())
	if errors.Is(err, errUsage) {
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatalf("%v", err)
	}
}

// run connects to the configured database and executes the command in args.
func run(ctx context.Context, dir string, args []string) (err error) {
	if len(args) < 1 {
		return errUsage
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	conn, dialect, err := db.Open(ctx, db.Options{
		Driver:          cfg.DBDriver,
		Host:            cfg.DBHost,
		Port:            cfg.DBPort,
		Name:            cfg.DBName,
		User:            cfg.DBUser,
		Password:        cfg.DBPassword,
		MultiStatements: true, // migration files hold several statements
	})
	if err != nil {
		return err
	}
	defer func() {
		// A failed close must not hide the error that ended the run.
		if closeErr := conn.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close database: %w", closeErr)
		}
	}()

	migrations, err := load(filepath.Join(dir, string(dialect)))
	if err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    BIGINT       NOT NULL PRIMARY KEY,
		applied_at VARCHAR(64)  NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return err
	}

	switch args[0] {
	case "up":
		return migrateUp(ctx, conn, dialect, migrations, applied)
	case "down":
		steps, err := parseSteps(args[1:])
		if err != nil {
			return err
		}
		return migrateDown(ctx, conn, dialect, migrations, applied, steps)
	default:
		return errUsage
	}
}

// parseSteps reads the optional N of "down [N]", which defaults to 1.
func parseSteps(args []string) (int, error) {
	if len(args) == 0 {
		return 1, nil
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n < 1 {
		return 0, errors.New("down: N must be a positive number")
	}
	return n, nil
}

// migrateUp applies every migration not in applied, oldest first.
func migrateUp(ctx context.Context, conn *sql.DB, d db.Dialect, migrations []migration, applied map[int64]bool) error {
	n := 0
	for _, m := range migrations {
		if applied[m.version] {
			continue
		}
		if err := applyFile(ctx, conn, d, m.up, m.version, true); err != nil {
			return fmt.Errorf("up %s: %w", m.name, err)
		}
		log.Printf("applied %s", m.name)
		n++
	}
	log.Printf("%s: %d migration(s) applied", d, n)
	return nil
}

// migrateDown rolls back the last steps migrations in applied, newest first.
func migrateDown(ctx context.Context, conn *sql.DB, d db.Dialect, migrations []migration, applied map[int64]bool, steps int) error {
	n := 0
	for i := len(migrations) - 1; i >= 0 && n < steps; i-- {
		m := migrations[i]
		if !applied[m.version] {
			continue
		}
		if m.down == "" {
			return fmt.Errorf("down %s: no .down.sql file", m.name)
		}
		if err := applyFile(ctx, conn, d, m.down, m.version, false); err != nil {
			return fmt.Errorf("down %s: %w", m.name, err)
		}
		log.Printf("rolled back %s", m.name)
		n++
	}
	log.Printf("%s: %d migration(s) rolled back", d, n)
	return nil
}

// load reads NNNN_name.up.sql / NNNN_name.down.sql pairs, sorted by version.
func load(dir string) ([]migration, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no migrations in %s", dir)
	}
	byVersion := map[int64]*migration{}
	for _, f := range files {
		base := filepath.Base(f)
		var name, kind string
		switch {
		case strings.HasSuffix(base, ".up.sql"):
			name, kind = strings.TrimSuffix(base, ".up.sql"), "up"
		case strings.HasSuffix(base, ".down.sql"):
			name, kind = strings.TrimSuffix(base, ".down.sql"), "down"
		default:
			return nil, fmt.Errorf("%s: want NNNN_name.up.sql or .down.sql", f)
		}
		prefix, _, _ := strings.Cut(name, "_")
		v, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: name must start with a number", f)
		}
		m := byVersion[v]
		if m == nil {
			m = &migration{version: v, name: name}
			byVersion[v] = m
		}
		if kind == "up" {
			m.up = f
		} else {
			m.down = f
		}
	}
	out := make([]migration, 0, len(byVersion))
	for _, m := range byVersion {
		if m.up == "" {
			return nil, fmt.Errorf("%s: missing .up.sql", m.name)
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

func appliedVersions(ctx context.Context, conn *sql.DB) (map[int64]bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer func(rows *sql.Rows) {
		err := rows.Close()
		if err != nil {
			panic(err)
		}
	}(rows)
	applied := map[int64]bool{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		applied[v] = true
	}
	return applied, rows.Err()
}

// applyFile executes one migration file and records it, in a single transaction.
// SQLite and PostgreSQL roll the whole file back on error; MySQL commits each
// DDL statement immediately, so a failed MySQL migration may need manual cleanup.
func applyFile(ctx context.Context, conn *sql.DB, d db.Dialect, file string, version int64, up bool) error {
	body, err := os.ReadFile(file) //nolint:gosec // G304: the operator chooses the migrations folder.
	if err != nil {
		return err
	}
	return db.WithTransaction(ctx, conn, nil, func(tx db.Querier) error {
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			return err
		}
		if up {
			_, err = tx.ExecContext(ctx,
				d.Rebind(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`),
				version, time.Now().UTC().Format(time.RFC3339))
		} else {
			_, err = tx.ExecContext(ctx,
				d.Rebind(`DELETE FROM schema_migrations WHERE version = ?`), version)
		}
		return err
	})
}
