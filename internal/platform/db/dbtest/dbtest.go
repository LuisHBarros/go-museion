// Package dbtest gives each test its own database. It is SQLite in a temp folder
// unless TEST_DB_DRIVER says postgres or mysql. Those run on the server at
// TEST_DB_HOST (127.0.0.1) and TEST_DB_PORT (the usual port), as TEST_DB_USER with
// TEST_DB_PASSWORD, who must be allowed to create databases. Never point them at a
// server that holds anything of value.
package dbtest

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go-museion/internal/platform/db"
)

// Open returns a migrated, empty database for one test, dropped when the test ends.
func Open(t testing.TB) (*sql.DB, db.Dialect) {
	t.Helper()
	return Connect(t, Migrated(t))
}

// Connect opens the database of Migrated or Empty until the test ends.
func Connect(t testing.TB, o db.Options) (*sql.DB, db.Dialect) {
	t.Helper()
	conn, dialect, err := db.Open(t.Context(), o) //nolint:gocritic // closed by the t.Cleanup
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn, dialect
}

// Migrated is Open for a test that connects by itself, such as with two servers. It does
// not record the migrations, so the server command refuses to start on it: that one needs
// Empty and its own migrate up.
func Migrated(t testing.TB) db.Options {
	t.Helper()
	switch Dialect(t) {
	case db.Postgres:
		template, err := postgresTemplate()
		if err != nil {
			t.Fatalf("postgres template: %v", err)
		}
		return create(t, " TEMPLATE "+template)
	case db.MySQL: // has no templates
		o := create(t, "")
		if err := migrateAll(t.Context(), o); err != nil {
			t.Fatal(err)
		}
		return o
	default:
		template, err := sqliteTemplate()
		if err != nil {
			t.Fatalf("sqlite template: %v", err)
		}
		o := Empty(t)
		if err := os.WriteFile(o.Name, template, 0o600); err != nil {
			t.Fatal(err)
		}
		return o
	}
}

// Empty returns a database without tables, dropped when the test ends.
func Empty(t testing.TB) db.Options {
	t.Helper()
	if Dialect(t) == db.SQLite {
		return db.Options{Driver: string(db.SQLite), Name: filepath.Join(t.TempDir(), "test.db")}
	}
	return create(t, "")
}

// Dialect returns the kind of database the tests run on.
func Dialect(t testing.TB) db.Dialect {
	t.Helper()
	switch d := db.Dialect(cmp.Or(os.Getenv("TEST_DB_DRIVER"), string(db.SQLite))); d {
	case db.SQLite, db.Postgres, db.MySQL:
		return d
	default:
		t.Fatalf("TEST_DB_DRIVER is %q, want sqlite, postgres or mysql", d)
		return ""
	}
}

// SQLiteOnly skips a test that is about SQLite itself on the other databases.
func SQLiteOnly(t testing.TB, why string) {
	t.Helper()
	if d := Dialect(t); d != db.SQLite {
		t.Skipf("SQLite only, not %s: %s", d, why)
	}
}

// NotSQLite skips a test on SQLite. End its name in Dialect: scripts/check-dialect-tests.sh
// then fails in CI if it does not run on the other databases.
func NotSQLite(t testing.TB, why string) {
	t.Helper()
	if Dialect(t) == db.SQLite {
		t.Skipf("not for SQLite: %s", why)
	}
}

// Migrate runs these files of migrations/<dialect>, in order.
func Migrate(t testing.TB, conn *sql.DB, d db.Dialect, files ...string) {
	t.Helper()
	for _, f := range files {
		if err := runFile(t.Context(), conn, filepath.Join(MigrationsDir(), string(d), f)); err != nil {
			t.Fatal(err)
		}
	}
}

// MigrationsDir returns the migrations folder of this repository.
func MigrationsDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "../../../../migrations")
}

// server returns the options of the test server, connected to its own database.
func server() db.Options {
	o := db.Options{
		Driver: os.Getenv("TEST_DB_DRIVER"), Host: cmp.Or(os.Getenv("TEST_DB_HOST"), "127.0.0.1"),
		Port: cmp.Or(os.Getenv("TEST_DB_PORT"), "5432"), Name: "postgres",
		User: cmp.Or(os.Getenv("TEST_DB_USER"), "postgres"), Password: os.Getenv("TEST_DB_PASSWORD"),
	}
	if o.Driver == string(db.MySQL) {
		o.Name = "mysql"
		o.Port = cmp.Or(os.Getenv("TEST_DB_PORT"), "3306")
		o.User = cmp.Or(os.Getenv("TEST_DB_USER"), "root")
	}
	return o
}

// create makes a database with a random name; suffix ends the CREATE DATABASE.
func create(t testing.TB, suffix string) db.Options {
	t.Helper()
	o := server()
	o.Name = "museion_test_" + strings.ToLower(rand.Text())
	if err := admin(t.Context(), "CREATE DATABASE "+o.Name+suffix); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		drop := "DROP DATABASE " + o.Name
		if o.Driver == string(db.Postgres) {
			drop += " WITH (FORCE)" // a connection that was just closed can still be there
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second) // t.Context is over
		defer cancel()
		if err := admin(ctx, drop); err != nil {
			t.Errorf("%s: %v", drop, err)
		}
	})
	return o
}

// admin runs statements on the server's own database, on one connection.
func admin(ctx context.Context, statements ...string) (err error) {
	pool, _, err := db.Open(ctx, server())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	pool.SetMaxOpenConns(1)
	for _, q := range statements {
		if _, err := pool.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", q, err)
		}
	}
	return nil
}

// sqliteTemplate returns the file of a migrated database.
var sqliteTemplate = sync.OnceValues(func() (_ []byte, err error) {
	dir, err := os.MkdirTemp("", "museion-template-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	name := filepath.Join(dir, "template.db")
	if err := migrateAll(context.Background(), db.Options{Driver: string(db.SQLite), Name: name}); err != nil {
		return nil, err
	}
	return os.ReadFile(name) //nolint:gosec // G304: made above.
})

// postgresTemplate returns the name of a migrated database to copy. It is named after
// the content of the migrations, so all test binaries share it, also in later runs.
var postgresTemplate = sync.OnceValues(func() (name string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	files, err := upFiles(db.Postgres)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	for _, f := range files {
		body, err := os.ReadFile(f) //nolint:gosec // G304: a file of this repository.
		if err != nil {
			return "", err
		}
		_, _ = hash.Write(body)
	}
	name = "museion_template_" + hex.EncodeToString(hash.Sum(nil))[:16]

	pool, _, err := db.Open(ctx, server())
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	pool.SetMaxOpenConns(1) // the lock belongs to the connection, and ends with it
	if _, err := pool.ExecContext(ctx, "SELECT pg_advisory_lock(7238201)"); err != nil {
		return "", err
	}
	var exists bool
	if err := pool.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", name).Scan(&exists); err != nil || exists {
		return name, err
	}
	// Under another name until it is complete.
	draft := server()
	draft.Name = name + "_draft"
	if err := admin(ctx, "DROP DATABASE IF EXISTS "+draft.Name+" WITH (FORCE)", "CREATE DATABASE "+draft.Name); err != nil {
		return "", err
	}
	if err := migrateAll(ctx, draft); err != nil {
		return "", err
	}
	return name, admin(ctx, "ALTER DATABASE "+draft.Name+" RENAME TO "+name)
})

func upFiles(d db.Dialect) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(MigrationsDir(), string(d), "*.up.sql")) // sorted
	if err == nil && len(files) == 0 {
		err = fmt.Errorf("no migrations for %s", d)
	}
	return files, err
}

// migrateAll applies every migration.
func migrateAll(ctx context.Context, o db.Options) (err error) {
	conn, d, err := db.Open(ctx, o)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	files, err := upFiles(d)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err := runFile(ctx, conn, f); err != nil {
			return err
		}
	}
	return nil
}

var commentLine = regexp.MustCompile(`(?m)^\s*--.*$`)

// runFile runs the statements of a file one by one, so the connection does not need
// db.Options.MultiStatements, which the server does not have either.
func runFile(ctx context.Context, conn *sql.DB, file string) error {
	body, err := os.ReadFile(file) //nolint:gosec // G304: a file of this repository.
	if err != nil {
		return err
	}
	for q := range strings.SplitSeq(commentLine.ReplaceAllString(string(body), "")+"\n", ";\n") {
		if strings.TrimSpace(q) == "" {
			continue
		}
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
	}
	return nil
}

// Race runs request n times at once, each with its number from 0, and waits for them. The
// connections are open before, or the first requests would be over before the last ones
// begin. On SQLite there is only one, so there the requests go one by one.
func Race(t testing.TB, conn *sql.DB, n int, request func(i int)) {
	t.Helper()
	if conn.Stats().MaxOpenConnections != 1 {
		openConns(t, conn, n)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			request(i)
		})
	}
	close(start)
	wg.Wait()
}

// openConns leaves n open connections in the pool. Each one is held until all are open, or
// the pool would give the same one again.
func openConns(t testing.TB, conn *sql.DB, n int) {
	t.Helper()
	conn.SetMaxIdleConns(n)
	var open, done sync.WaitGroup
	open.Add(n)
	for range n {
		done.Go(func() {
			c, err := conn.Conn(t.Context())
			open.Done()
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = c.Close() }() // back to the pool
			open.Wait()
		})
	}
	done.Wait()
}
