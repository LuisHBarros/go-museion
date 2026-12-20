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
	if flag.NArg() < 1 {
		flag.Usage()
		os.Exit(2)
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	ctx := context.Background()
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
		log.Fatalf("%v", err)
	}
	defer func(conn *sql.DB) {
		err := conn.Close()
		if err != nil {
			panic(err)
		}
	}(conn)

	migrations, err := load(filepath.Join(*dir, string(dialect)))
	if err != nil {
		log.Fatalf("%v", err)
	}
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    BIGINT       NOT NULL PRIMARY KEY,
		applied_at VARCHAR(64)  NOT NULL
	)`); err != nil {
		log.Fatalf("create schema_migrations: %v", err)
	}
	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		log.Fatalf("%v", err)
	}

	switch flag.Arg(0) {
	case "up":
		n := 0
		for _, m := range migrations {
			if applied[m.version] {
				continue
			}
			if err := run(ctx, conn, dialect, m.up, m.version, true); err != nil {
				log.Fatalf("up %s: %v", m.name, err)
			}
			log.Printf("applied %s", m.name)
			n++
		}
		log.Printf("%s: %d migration(s) applied", dialect, n)
	case "down":
		steps := 1
		if flag.NArg() > 1 {
			if steps, err = strconv.Atoi(flag.Arg(1)); err != nil || steps < 1 {
				log.Fatalf("down: N must be a positive number")
			}
		}
		n := 0
		for i := len(migrations) - 1; i >= 0 && n < steps; i-- {
			m := migrations[i]
			if !applied[m.version] {
				continue
			}
			if m.down == "" {
				log.Fatalf("down %s: no .down.sql file", m.name)
			}
			if err := run(ctx, conn, dialect, m.down, m.version, false); err != nil {
				log.Fatalf("down %s: %v", m.name, err)
			}
			log.Printf("rolled back %s", m.name)
			n++
		}
		log.Printf("%s: %d migration(s) rolled back", dialect, n)
	default:
		flag.Usage()
		os.Exit(2)
	}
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

// run executes one migration file and records it, in a single transaction.
// SQLite and PostgreSQL roll the whole file back on error; MySQL commits each
// DDL statement immediately, so a failed MySQL migration may need manual cleanup.
func run(ctx context.Context, conn *sql.DB, d db.Dialect, file string, version int64, up bool) error {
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
