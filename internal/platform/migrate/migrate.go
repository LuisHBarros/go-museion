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
// stay applied. Once ctx is done no other file starts, see apply.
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

// Status lists the migrations and whether each one is applied, or was started and did
// not finish. It also lists those of a newer version, which this one does not have. It
// changes nothing.
func (m *Migrator) Status(ctx context.Context) error {
	applied, err := m.applied(ctx)
	if err != nil {
		return err
	}
	for _, mig := range m.migrations {
		state := "pending"
		if finished, recorded := applied[mig.version]; finished {
			state = "applied"
		} else if recorded {
			state = "unfinished"
		}
		m.printf("%s %s\n", state, mig.name)
	}
	for _, version := range m.unknown(applied) {
		state := "unknown"
		if !applied[version] {
			state = "unknown, unfinished"
		}
		m.printf("%s %04d\n", state, version)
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
// with these applied versions. After a migration that did not finish, nobody knows what
// the schema is. An older version would roll back the wrong migration.
func (m *Migrator) refuse(applied map[int64]bool) error {
	for _, version := range slices.Sorted(maps.Keys(applied)) {
		if !applied[version] {
			return fmt.Errorf("migration %04d did not finish: restore the backup", version)
		}
	}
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

// appliedVersions returns the recorded versions. The value is false for one that did not
// finish: its applied_at is empty, see applyInSteps.
func appliedVersions(ctx context.Context, conn db.Querier) (map[int64]bool, error) {
	rows, err := conn.QueryContext(ctx, `SELECT version, applied_at FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	applied := map[int64]bool{}
	for rows.Next() {
		var version int64
		var appliedAt string
		if err := rows.Scan(&version, &appliedAt); err != nil {
			return nil, fmt.Errorf("read schema_migrations: %w", err)
		}
		applied[version] = appliedAt != ""
	}
	return applied, rows.Err()
}

// apply executes one migration file and records it. SQLite and PostgreSQL do both in a
// single transaction, and roll the whole file back on error or when ctx is done.
func (m *Migrator) apply(ctx context.Context, conn *sql.Conn, file string, version int64, up bool) error {
	body, err := fs.ReadFile(m.files, file)
	if err != nil {
		return err
	}
	if m.dialect == db.MySQL {
		return applyInSteps(ctx, conn, string(body), version, up)
	}
	return db.WithTransaction(ctx, conn, nil, func(tx db.Querier) error {
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			return err
		}
		if up {
			_, err = m.dialect.Exec(ctx, tx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
				version, now())
		} else {
			_, err = m.dialect.Exec(ctx, tx, `DELETE FROM schema_migrations WHERE version = ?`, version)
		}
		return err
	})
}

// applyInSteps is apply for MySQL, which commits each DDL statement immediately and so
// cannot roll a file back. The version has an empty applied_at while the file runs, and
// keeps it if the file fails or the process dies: refuse then finds it.
//
// Once started, the file runs to its end even when ctx is done.
func applyInSteps(ctx context.Context, conn db.Querier, body string, version int64, up bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	start := `INSERT INTO schema_migrations (version, applied_at) VALUES (?, '')`
	if !up {
		start = `UPDATE schema_migrations SET applied_at = '' WHERE version = ?`
	}
	if _, err := conn.ExecContext(ctx, start, version); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, body); err != nil {
		return err
	}
	var err error
	if up {
		_, err = conn.ExecContext(ctx, `UPDATE schema_migrations SET applied_at = ? WHERE version = ?`, now(), version)
	} else {
		_, err = conn.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = ?`, version)
	}
	return err
}

// now returns the applied_at of a migration that has just finished.
func now() string {
	return time.Now().UTC().Format(time.RFC3339)
}
