package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// runMainEnv makes the test binary behave as the migrate command, so the
// tests can check exit codes and stderr of a real process.
const runMainEnv = "MIGRATE_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// workspace is a temp folder with its own migrations/sqlite and database.
type workspace struct {
	dir, dbPath string
}

// newWorkspace creates migrations 1 to 3; number N creates the table tN.
func newWorkspace(t *testing.T) workspace {
	t.Helper()
	dir := t.TempDir()
	w := workspace{dir: dir, dbPath: filepath.Join(dir, "test.db")}
	if err := os.MkdirAll(filepath.Join(dir, "migrations", "sqlite"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	w.write(t, "0001_one.up.sql", `CREATE TABLE t1 (id INTEGER); INSERT INTO t1 VALUES (1);`)
	w.write(t, "0001_one.down.sql", `DROP TABLE t1;`)
	w.write(t, "0002_two.up.sql", `CREATE TABLE t2 (id INTEGER);`)
	w.write(t, "0002_two.down.sql", `DROP TABLE t2;`)
	w.write(t, "0003_three.up.sql", `CREATE TABLE t3 (id INTEGER);`)
	w.write(t, "0003_three.down.sql", `DROP TABLE t3;`)
	return w
}

func (w workspace) path(name string) string {
	return filepath.Join(w.dir, "migrations", "sqlite", name)
}

func (w workspace) write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(w.path(name), []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func (w workspace) remove(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(w.path(name)); err != nil {
		t.Fatalf("remove %s: %v", name, err)
	}
}

// migrate runs the command and checks its exit code and that stderr contains
// the wanted messages, in order. The working directory and the explicit
// environment keep it away from the repository's .env and database.
func (w workspace) migrate(t *testing.T, wantCode int, wantStderr []string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = w.dir
	cmd.Env = []string{
		runMainEnv + "=1", "DB_DRIVER=sqlite", "DB_NAME=" + w.dbPath,
		"GORACE=atexit_sleep_ms=0",              // under -race, don't wait 1s at every exit
		"GOCOVERDIR=" + os.Getenv("GOCOVERDIR"), // set by go test -cover, to count what this process runs
	}
	if dir := os.Getenv("GOCOVERDIR"); dir != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+dir) // counts the code this process runs, see make test
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	err = cmd.Run()
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		t.Fatalf("migrate %v: %v", args, err)
	}
	if code := cmd.ProcessState.ExitCode(); code != wantCode {
		t.Errorf("migrate %v: exit code %d, want %d; stderr:\n%s", args, code, wantCode, &stderr)
	}
	rest := stderr.String()
	for _, want := range wantStderr {
		_, after, found := strings.Cut(rest, want)
		if !found {
			t.Errorf("migrate %v: stderr lacks %q (in order); stderr:\n%s", args, want, &stderr)
			continue
		}
		rest = after
	}
}

// up applies every migration, as the starting point of the down tests.
func (w workspace) up(t *testing.T) {
	t.Helper()
	w.migrate(t, 0, nil, "up")
	w.checkApplied(t, "1", "2", "3")
}

// checkApplied checks that exactly these versions are recorded and that
// exactly their tables exist.
func (w workspace) checkApplied(t *testing.T, versions ...string) {
	t.Helper()
	var tables []string
	for _, v := range versions {
		tables = append(tables, "t"+v)
	}
	if got := w.query(t, `SELECT version FROM schema_migrations ORDER BY version`); !slices.Equal(got, versions) {
		t.Errorf("recorded versions %v, want %v", got, versions)
	}
	if got := w.query(t, `SELECT name FROM sqlite_master WHERE type = 'table' AND name LIKE 't%' ORDER BY name`); !slices.Equal(got, tables) {
		t.Errorf("tables %v, want %v", got, tables)
	}
}

func (w workspace) query(t *testing.T, q string) []string {
	t.Helper()
	conn, err := sql.Open("sqlite", w.dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = conn.Close() }()
	rows, err := conn.QueryContext(t.Context(), q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return out
}

func TestUp(t *testing.T) {
	w := newWorkspace(t)
	w.migrate(t, 0, []string{
		"applied 0001_one\n", "applied 0002_two\n", "applied 0003_three\n",
		"sqlite: 3 migration(s) applied\n",
	}, "up")
	w.checkApplied(t, "1", "2", "3")

	w.migrate(t, 0, []string{"sqlite: 0 migration(s) applied\n"}, "up")
	w.checkApplied(t, "1", "2", "3")
	if got := w.query(t, `SELECT id FROM t1`); len(got) != 1 {
		t.Errorf("t1 has %d rows after a repeated up, want 1", len(got))
	}
}

func TestUpAppliesOnlyPending(t *testing.T) {
	w := newWorkspace(t)
	w.up(t)
	w.migrate(t, 0, nil, "down")
	w.migrate(t, 0, []string{"applied 0003_three\n", "sqlite: 1 migration(s) applied\n"}, "up")
	w.checkApplied(t, "1", "2", "3")
}

// A failing file is rolled back whole; the ones before it stay applied.
func TestUpFailingMigration(t *testing.T) {
	w := newWorkspace(t)
	w.write(t, "0002_two.up.sql", `CREATE TABLE t2 (id INTEGER); INSERT INTO missing VALUES (1);`)
	w.migrate(t, 1, []string{"applied 0001_one\n", "up 0002_two: ", "missing"}, "up")
	w.checkApplied(t, "1")
}

func TestUpNoMigrations(t *testing.T) {
	w := newWorkspace(t)
	w.migrate(t, 1, []string{"no migrations in sqlite"}, "-dir", "nowhere", "up")
}

func TestDown(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantStderr []string
		want       []string
	}{
		{
			"last one",
			[]string{"down"},
			[]string{"rolled back 0003_three\n", "sqlite: 1 migration(s) rolled back\n"},
			[]string{"1", "2"},
		},
		{
			"last N",
			[]string{"down", "2"},
			[]string{"rolled back 0003_three\n", "rolled back 0002_two\n", "sqlite: 2 migration(s) rolled back\n"},
			[]string{"1"},
		},
		{
			"more than applied",
			[]string{"down", "9"},
			[]string{"rolled back 0001_one\n", "sqlite: 3 migration(s) rolled back\n"},
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorkspace(t)
			w.up(t)
			w.migrate(t, 0, tt.wantStderr, tt.args...)
			w.checkApplied(t, tt.want...)
		})
	}
}

// Migrations that are not applied don't count towards N.
func TestDownSkipsPending(t *testing.T) {
	w := newWorkspace(t)
	w.up(t)
	w.migrate(t, 0, nil, "down")
	w.migrate(t, 0, []string{"rolled back 0002_two\n", "sqlite: 1 migration(s) rolled back\n"}, "down")
	w.checkApplied(t, "1")
}

func TestDownMissingFile(t *testing.T) {
	w := newWorkspace(t)
	w.remove(t, "0002_two.down.sql")
	w.up(t)
	w.migrate(t, 1, []string{"rolled back 0003_three\n", "down 0002_two: no .down.sql file\n"}, "down", "2")
	w.checkApplied(t, "1", "2")
}

func TestDownFailingMigration(t *testing.T) {
	w := newWorkspace(t)
	w.write(t, "0003_three.down.sql", `DROP TABLE t3; DROP TABLE missing;`)
	w.up(t)
	w.migrate(t, 1, []string{"down 0003_three: ", "missing"}, "down")
	w.checkApplied(t, "1", "2", "3")
}

func TestDownBadCount(t *testing.T) {
	for _, n := range []string{"0", "abc", ""} {
		t.Run("N="+n, func(t *testing.T) {
			w := newWorkspace(t)
			w.up(t)
			w.migrate(t, 1, []string{"down: N must be a positive number\n"}, "down", n)
			w.checkApplied(t, "1", "2", "3")
		})
	}
}

func TestUsageErrors(t *testing.T) {
	usage := []string{"usage: migrate [-dir migrations] up | down [N] | status\n", "-dir"}

	for name, args := range map[string][]string{
		"no command": nil, "unknown command": {"sideways"}, "extra argument": {"up", "2"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorkspace(t)
			w.migrate(t, 2, usage, args...)
			if _, err := os.Stat(w.dbPath); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("database was opened: stat error %v", err)
			}
		})
	}
}

func TestStatus(t *testing.T) {
	w := newWorkspace(t)
	w.migrate(t, 0, []string{"pending 0001_one\n", "pending 0002_two\n", "pending 0003_three\n"}, "status")
	w.up(t)
	w.migrate(t, 0, nil, "down")
	w.migrate(t, 0, []string{"applied 0001_one\n", "applied 0002_two\n", "pending 0003_three\n"}, "status")
	w.migrate(t, 0, nil, "up")
	w.remove(t, "0003_three.up.sql")
	w.remove(t, "0003_three.down.sql")
	w.migrate(t, 0, []string{"applied 0002_two\n", "unknown 0003\n"}, "status")
}

// Only MySQL leaves a migration unfinished, but every database refuses to go on.
func TestUnfinishedMigration(t *testing.T) {
	w := newWorkspace(t)
	w.up(t)
	w.query(t, `UPDATE schema_migrations SET applied_at = '' WHERE version = 3`)
	for _, command := range []string{"up", "down"} {
		w.migrate(t, 1, []string{"migration 0003 did not finish: restore the backup\n"}, command)
		w.checkApplied(t, "1", "2", "3")
	}
	w.migrate(t, 0, []string{"applied 0002_two\n", "unfinished 0003_three\n"}, "status")
	w.remove(t, "0003_three.up.sql")
	w.remove(t, "0003_three.down.sql")
	w.migrate(t, 0, []string{"applied 0002_two\n", "unknown, unfinished 0003\n"}, "status")
	w.migrate(t, 1, []string{"migration 0003 did not finish"}, "up")
}
