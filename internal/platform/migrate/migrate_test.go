package migrate

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"path/filepath"
	"testing"

	"go-museion/internal/platform/db"
)

// cancelOn cancels the context of a migration when its file starts, before it runs.
type cancelOn struct {
	db.Querier
	file   string
	cancel context.CancelFunc
}

func (c cancelOn) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if query == c.file {
		c.cancel()
	}
	return c.Querier.ExecContext(ctx, query, args...)
}

// newRecorded returns a SQLite database that ran setup and has these migrations recorded.
func newRecorded(t *testing.T, setup string, versions ...int64) *sql.DB {
	t.Helper()
	conn, _, err := db.Open(t.Context(), db.Options{Driver: "sqlite", Name: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(t.Context(), `CREATE TABLE schema_migrations (
 version BIGINT NOT NULL PRIMARY KEY, applied_at VARCHAR(64) NOT NULL);`+setup); err != nil {
		t.Fatal(err)
	}
	for _, version := range versions {
		if _, err := conn.ExecContext(t.Context(), `INSERT INTO schema_migrations VALUES (?, 'before')`, version); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

func wantRecorded(t *testing.T, conn *sql.DB, want map[int64]bool) {
	t.Helper()
	if got, err := appliedVersions(t.Context(), conn); err != nil || !maps.Equal(got, want) {
		t.Errorf("recorded %v, %v; want %v", got, err, want)
	}
}

const (
	create = `CREATE TABLE t (id INTEGER); CREATE TABLE u (id INTEGER)`
	drop   = `DROP TABLE t; DROP TABLE u`
)

// The steps for MySQL also run on SQLite, which every test run has. The tests with
// Dialect in their name check them on MySQL.
func TestApplyInSteps(t *testing.T) {
	for _, tt := range []struct {
		name, file string
		up, fails  bool
		want       map[int64]bool // false if it did not finish
	}{
		{"up", create, true, false, map[int64]bool{1: true, 2: true}},
		{"up fails", create + `; INSERT INTO missing VALUES (1)`, true, true, map[int64]bool{1: true, 2: false}},
		{"down", drop, false, false, map[int64]bool{1: true}},
		{"down fails", drop + `; DROP TABLE missing`, false, true, map[int64]bool{1: true, 2: false}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setup, versions := "", []int64{1}
			if !tt.up {
				setup, versions = create, []int64{1, 2}
			}
			conn := newRecorded(t, setup, versions...)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := applyInSteps(ctx, cancelOn{conn, tt.file, cancel}, tt.file, 2, tt.up)
			if (err != nil) != tt.fails || errors.Is(err, context.Canceled) {
				t.Errorf("cancelled while it runs: %v, want it to run to its end", err)
			}
			wantRecorded(t, conn, tt.want)
		})
	}
}

// A file that never started must not be recorded as unfinished.
func TestApplyInStepsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	conn := newRecorded(t, create, 1)
	for name, err := range map[string]error{
		"up":   applyInSteps(ctx, conn, create, 2, true),
		"down": applyInSteps(ctx, conn, drop, 1, false),
	} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v, want %v", name, err, context.Canceled)
		}
	}
	wantRecorded(t, conn, map[int64]bool{1: true})
}
