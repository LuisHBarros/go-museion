// Package migrate applies and rolls back the SQL migrations of the database, and
// tells whether a database matches the ones a server was built with.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"time"

	"go-museion/internal/platform/db"
)

// Migrator runs the migrations of one dialect on one database.
type Migrator struct {
	conn       *sql.DB
	dialect    db.Dialect
	files      fs.FS
	migrations []migration // oldest first
	out        io.Writer
}

// New returns a Migrator for the migrations in files, which has one folder per
// dialect. conn must allow several statements in one Exec (db.Options.MultiStatements)
// to run migrations, but not for Status and Check. Progress is written to out, one line
// per migration.
func New(conn *sql.DB, dialect db.Dialect, files fs.FS, out io.Writer) (*Migrator, error) {
	migrations, err := load(files, dialect)
	if err != nil {
		return nil, err
	}
	return &Migrator{conn: conn, dialect: dialect, files: files, migrations: migrations, out: out}, nil
}

// Up applies every pending migration, oldest first. If one fails, those before it
// stay applied.
func (m *Migrator) Up(ctx context.Context) error {
	return m.locked(ctx, func(conn *sql.Conn, applied map[int64]bool) error {
		n := 0
		for _, mig := range m.migrations {
			if applied[mig.version] {
				continue
			}
			if err := m.apply(ctx, conn, mig.up, mig.version, true); err != nil {
				return fmt.Errorf("up %s: %w", mig.name, err)
			}
			m.printf("applied %s\n", mig.name)
			n++
		}
		m.printf("%s: %d migration(s) applied\n", m.dialect, n)
		return nil
	})
}

// Down rolls back the last steps applied migrations, newest first.
func (m *Migrator) Down(ctx context.Context, steps int) error {
	return m.locked(ctx, func(conn *sql.Conn, applied map[int64]bool) error {
		n := 0
		for _, mig := range slices.Backward(m.migrations) {
			if n == steps {
				break
			}
			if !applied[mig.version] {
				continue
			}
			if mig.down == "" {
				return fmt.Errorf("down %s: no .down.sql file", mig.name)
			}
			if err := m.apply(ctx, conn, mig.down, mig.version, false); err != nil {
				return fmt.Errorf("down %s: %w", mig.name, err)
			}
			m.printf("rolled back %s\n", mig.name)
			n++
		}
		m.printf("%s: %d migration(s) rolled back\n", m.dialect, n)
		return nil
	})
}

// Status lists the migrations and whether each one is applied. It also lists those
// applied by a newer version, which this one does not have. It changes nothing.
func (m *Migrator) Status(ctx context.Context) error {
	applied, err := m.applied(ctx)
	if err != nil {
		return err
	}
	for _, mig := range m.migrations {
		state := "pending"
		if applied[mig.version] {
			state = "applied"
		}
		m.printf("%s %s\n", state, mig.name)
	}
	for _, version := range m.unknown(applied) {
		m.printf("unknown %04d\n", version)
	}
	return nil
}

// Check returns an error that says what to do unless the database has exactly the
// migrations of this Migrator. It changes nothing.
func (m *Migrator) Check(ctx context.Context) error {
	applied, err := m.applied(ctx)
	if err != nil {
		return err
	}
	if err := m.refuse(applied); err != nil {
		return err
	}
	switch behind := len(m.migrations) - len(applied); behind {
	case 0:
		return nil
	case 1:
		return errors.New("database is 1 migration behind, run: server migrate up")
	default:
		return fmt.Errorf("database is %d migrations behind, run: server migrate up", behind)
	}
}

// refuse returns an error that says what to do if this version must not touch a database
// with these applied versions. An older version would roll back the wrong migration.
func (m *Migrator) refuse(applied map[int64]bool) error {
	if unknown := m.unknown(applied); len(unknown) > 0 {
		return fmt.Errorf("database has migration %04d, which this version does not know: run the newer version that added it, or restore a backup",
			unknown[len(unknown)-1])
	}
	return nil
}

// unknown returns the applied versions that have no migration here, oldest first.
func (m *Migrator) unknown(applied map[int64]bool) []int64 {
	var out []int64
	for _, version := range slices.Sorted(maps.Keys(applied)) {
		if !slices.ContainsFunc(m.migrations, func(mig migration) bool { return mig.version == version }) {
			out = append(out, version)
		}
	}
	return out
}

func (m *Migrator) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(m.out, format, args...)
}

// applied returns the applied versions: none if nothing was ever migrated.
func (m *Migrator) applied(ctx context.Context) (map[int64]bool, error) {
	exists := `SELECT COUNT(*) FROM information_schema.tables WHERE table_name = 'schema_migrations' AND table_schema = `
	switch m.dialect {
	case db.SQLite:
		exists = `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`
	case db.Postgres:
		exists += `current_schema()`
	default:
		exists += `DATABASE()`
	}
	var n int
	if err := m.conn.QueryRowContext(ctx, exists).Scan(&n); err != nil {
		return nil, fmt.Errorf("look for schema_migrations: %w", err)
	}
	if n == 0 {
		return map[int64]bool{}, nil
	}
	return appliedVersions(ctx, m.conn)
}

func appliedVersions(ctx context.Context, conn db.Querier) (map[int64]bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	applied := map[int64]bool{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("read schema_migrations: %w", err)
		}
		applied[v] = true
	}
	return applied, rows.Err()
}

// apply executes one migration file and records it, in a single transaction.
// SQLite and PostgreSQL roll the whole file back on error; MySQL commits each
// DDL statement immediately, so a failed MySQL migration may need manual cleanup.
func (m *Migrator) apply(ctx context.Context, conn *sql.Conn, file string, version int64, up bool) error {
	body, err := fs.ReadFile(m.files, file)
	if err != nil {
		return err
	}
	return db.WithTransaction(ctx, conn, nil, func(tx db.Querier) error {
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			return err
		}
		if up {
			_, err = m.dialect.Exec(ctx, tx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
				version, time.Now().UTC().Format(time.RFC3339))
		} else {
			_, err = m.dialect.Exec(ctx, tx, `DELETE FROM schema_migrations WHERE version = ?`, version)
		}
		return err
	})
}
