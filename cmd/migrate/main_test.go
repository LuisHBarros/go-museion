package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/db/dbtest"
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

// workspace is a temp folder with its own migrations/<dialect>, and a database.
type workspace struct {
	dir     string
	options db.Options
	conn    *sql.DB
	dialect db.Dialect
}

// newWorkspace creates migrations 1 to 3; number N creates the table tN.
func newWorkspace(t *testing.T) workspace {
	t.Helper()
	dir := t.TempDir()
	w := workspace{dir: dir, options: dbtest.Empty(t)}
	w.conn, w.dialect = dbtest.Connect(t, w.options)
	if err := os.MkdirAll(filepath.Join(dir, "migrations", string(w.dialect)), 0o750); err != nil {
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
	return filepath.Join(w.dir, "migrations", string(w.dialect), name)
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
		runMainEnv + "=1", "DB_DRIVER=" + w.options.Driver, "DB_NAME=" + w.options.Name, "DB_HOST=" + w.options.Host,
		"DB_PORT=" + w.options.Port, "DB_USER=" + w.options.User, "DB_PASSWORD=" + w.options.Password,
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
	if got := w.query(t, tablesQuery[w.dialect]); !slices.Equal(got, tables) {
		t.Errorf("tables %v, want %v", got, tables)
	}
}

// tablesQuery lists the tables that newWorkspace names.
var tablesQuery = map[db.Dialect]string{
	db.SQLite:   `SELECT name FROM sqlite_master WHERE type = 'table' AND name LIKE 't%' ORDER BY name`,
	db.Postgres: `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_name LIKE 't%' ORDER BY table_name`,
	db.MySQL:    `SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name LIKE 't%' ORDER BY table_name`,
}

// allTablesQuery lists every table.
var allTablesQuery = map[db.Dialect]string{
	db.SQLite:   `SELECT name FROM sqlite_master WHERE type = 'table'`,
	db.Postgres: `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public'`,
	db.MySQL:    `SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE()`,
}

// skipOnMySQL skips a test of a failed file being rolled back whole.
func (w workspace) skipOnMySQL(t *testing.T) {
	t.Helper()
	if w.dialect == db.MySQL {
		t.Skip("MySQL commits each DDL statement at once, so the first ones stay")
	}
}

func (w workspace) query(t *testing.T, q string) []string {
	t.Helper()
	rows, err := w.conn.QueryContext(t.Context(), q)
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

// summary is the last line that the command logs.
func summary(t *testing.T, n int, what string) string {
	return fmt.Sprintf("%s: %d migration(s) %s\n", dbtest.Dialect(t), n, what)
}

func TestUp(t *testing.T) {
	w := newWorkspace(t)
	w.migrate(t, 0, []string{
		"applied 0001_one\n", "applied 0002_two\n", "applied 0003_three\n",
		summary(t, 3, "applied"),
	}, "up")
	w.checkApplied(t, "1", "2", "3")

	w.migrate(t, 0, []string{summary(t, 0, "applied")}, "up")
	w.checkApplied(t, "1", "2", "3")
	if got := w.query(t, `SELECT id FROM t1`); len(got) != 1 {
		t.Errorf("t1 has %d rows after a repeated up, want 1", len(got))
	}
}

func TestUpAppliesOnlyPending(t *testing.T) {
	w := newWorkspace(t)
	w.up(t)
	w.migrate(t, 0, nil, "down")
	w.migrate(t, 0, []string{"applied 0003_three\n", summary(t, 1, "applied")}, "up")
	w.checkApplied(t, "1", "2", "3")
}

// A failing file is rolled back whole; the ones before it stay applied.
func TestUpFailingMigration(t *testing.T) {
	w := newWorkspace(t)
	w.skipOnMySQL(t)
	w.write(t, "0002_two.up.sql", `CREATE TABLE t2 (id INTEGER); INSERT INTO missing VALUES (1);`)
	w.migrate(t, 1, []string{"applied 0001_one\n", "up 0002_two: ", "missing"}, "up")
	w.checkApplied(t, "1")
}

func TestUpNoMigrations(t *testing.T) {
	w := newWorkspace(t)
	w.migrate(t, 1, []string{"no migrations in " + string(w.dialect)}, "-dir", "nowhere", "up")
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
			[]string{"rolled back 0003_three\n", summary(t, 1, "rolled back")},
			[]string{"1", "2"},
		},
		{
			"last N",
			[]string{"down", "2"},
			[]string{"rolled back 0003_three\n", "rolled back 0002_two\n", summary(t, 2, "rolled back")},
			[]string{"1"},
		},
		{
			"more than applied",
			[]string{"down", "9"},
			[]string{"rolled back 0001_one\n", summary(t, 3, "rolled back")},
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
	w.migrate(t, 0, []string{"rolled back 0002_two\n", summary(t, 1, "rolled back")}, "down")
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
	w.skipOnMySQL(t)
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
			w.options.Host, w.options.Name = "nowhere.invalid", "" // it must not connect
			w.migrate(t, 2, usage, args...)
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

// The real migrations go up, down and up again on an empty database.
func TestRepositoryMigrations(t *testing.T) {
	w := newWorkspace(t)
	files, err := filepath.Glob(filepath.Join(dbtest.MigrationsDir(), string(w.dialect), "*.up.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("migrations: %v, %v", files, err)
	}
	n := len(files)
	applied := func(want int) {
		t.Helper()
		if got := w.query(t, `SELECT version FROM schema_migrations`); len(got) != want {
			t.Errorf("%d migrations recorded, want %d", len(got), want)
		}
	}
	dir := []string{"-dir", dbtest.MigrationsDir()}
	w.migrate(t, 0, []string{summary(t, n, "applied")}, append(dir, "up")...)
	applied(n)
	w.migrate(t, 0, []string{summary(t, n, "rolled back")}, append(dir, "down", strconv.Itoa(n))...)
	applied(0)
	if left := w.query(t, allTablesQuery[w.dialect]); !slices.Equal(left, []string{"schema_migrations"}) {
		t.Errorf("tables left after all downs: %v", left)
	}
	w.migrate(t, 0, []string{summary(t, n, "applied")}, append(dir, "up")...)
	applied(n)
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
