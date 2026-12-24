package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"go-museion/internal/modules/collections"
	"go-museion/internal/modules/library"
	"go-museion/internal/modules/library/api"
	"go-museion/internal/modules/reading"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/migrate"
	"go-museion/internal/platform/storage"
	"go-museion/migrations"
)

// TestReaderDialect requires a dedicated empty test database. The
// SQLite suite uses a fresh file for every test by default.
func TestReaderDialect(t *testing.T) {
	options := readerDatabase(t)
	driver := options.Driver
	s := newTestServerOn(t, options)
	// Only roll back after all CREATE statements succeeded on the empty database.
	defer rollbackTestSchema(t, s, driver)
	token := s.login(t, "reader")
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)}), token, 201, nil)
	s.stop()
	var list struct {
		Total int
		Items []readerLinks
	}
	s.do(t, jsonRequest(t, "GET", "/library/books?q=tolkien+HOBBIT&series_id=1&sort=series&format=cbz&format=epub", ""), token, 200, &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].File == "" {
		t.Fatal(list)
	}
	s.do(t, jsonRequest(t, "GET", list.Items[0].Cover, ""), "", 200, nil)
	s.do(t, jsonRequest(t, "PUT", "/library/authors/1", `{"name":"Ação"}`), token, 200, nil)
	s.do(t, jsonRequest(t, "GET", "/library/books?q=acao&author_id=1", ""), token, 200, &list)
	if list.Total != 1 {
		t.Fatal(list)
	}
	if n, err := library.NewService(s.conn, db.Dialect(driver), nil).TotalBytes(t.Context()); err != nil || n == 0 {
		t.Errorf("size of the library = %d, %v; want the one of the book", n, err)
	}
	checkBackendDefaults(t, s, db.Dialect(driver))
	checkMoves(t, s, db.Dialect(driver))
	checkUserData(t, s, db.Dialect(driver), token)
	checkBookUIDMigration(t, s, db.Dialect(driver))
}

// TestMigrateDialect applies the migrations twice at once on the same empty database
// as TestReaderDialect: both succeed, and each migration is applied once.
func TestMigrateDialect(t *testing.T) {
	options := readerDatabase(t)
	conn, dialect, err := db.Open(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var out [2]strings.Builder
	var errs [2]error
	var both sync.WaitGroup
	for i := range out {
		both.Go(func() { errs[i] = migrate.Run(t.Context(), options, migrations.Files, &out[i], []string{"up"}) })
	}
	both.Wait()
	migrator, err := migrate.New(conn, dialect, migrations.Files, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := migrator.Down(context.WithoutCancel(t.Context()), math.MaxInt); err != nil {
			t.Error(err)
		}
	}()
	if err := errors.Join(errs[:]...); err != nil {
		t.Fatalf("migrate up twice at once: %v", err)
	}
	if err := migrator.Check(t.Context()); err != nil {
		t.Error(err)
	}
	files, err := fs.Glob(migrations.Files, string(dialect)+"/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out[0].String()+out[1].String(), "applied 0"); n != len(files) {
		t.Errorf("%d migrations applied, want %d once; output:\n%s\n%s", n, len(files), &out[0], &out[1])
	}
}

// testMigrator runs migrations of its own on the empty test database.
type testMigrator struct {
	*migrate.Migrator
	dialect db.Dialect
	conn    *sql.DB
	files   fstest.MapFS
	out     strings.Builder
}

// newTestMigrator returns a migrator for files, by their name without the folder of the
// dialect. At the end it drops the tables, which must be all that the files create.
func newTestMigrator(t *testing.T, options db.Options, files map[string]string, tables ...string) *testMigrator {
	t.Helper()
	conn, dialect, err := db.Open(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range append(tables, "schema_migrations") {
			if _, err := conn.ExecContext(context.WithoutCancel(t.Context()), "DROP TABLE IF EXISTS "+table); err != nil {
				t.Error(err)
			}
		}
		_ = conn.Close()
	})
	m := &testMigrator{dialect: dialect, conn: conn, files: fstest.MapFS{}}
	for name, body := range files {
		m.write(name, body)
	}
	if m.Migrator, err = migrate.New(conn, dialect, m.files, &m.out); err != nil {
		t.Fatal(err)
	}
	return m
}

// write replaces a file, which the migrator only reads when it runs it.
func (m *testMigrator) write(name, body string) {
	m.files[string(m.dialect)+"/"+name] = &fstest.MapFile{Data: []byte(body)}
}

func (m *testMigrator) wantStatus(t *testing.T, want string) {
	t.Helper()
	m.out.Reset()
	if err := m.Status(t.Context()); err != nil || m.out.String() != want {
		t.Errorf("status: %v, want:\n%s\ngot:\n%s", err, want, &m.out)
	}
}

// ready applies the migrations if command is "down", so that there is something to undo.
func (m *testMigrator) ready(t *testing.T, command string) {
	t.Helper()
	if command != "down" {
		return
	}
	if err := m.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// upOrDown runs command, on all migrations.
func (m *testMigrator) upOrDown(ctx context.Context, command string) error {
	if command == "up" {
		return m.Up(ctx)
	}
	return m.Down(ctx, math.MaxInt)
}

// TestMigrateUnfinishedDialect runs a file whose second statement fails. PostgreSQL rolls
// it back, so it can run again. MySQL has committed the first one: every command must say
// so, and not run the file again or call it applied.
func TestMigrateUnfinishedDialect(t *testing.T) {
	options := readerDatabase(t)
	for _, tt := range []struct {
		command, file, bad string
		before, after      string // the status if the file is rolled back, and once it ran
	}{
		{"up", "0001_half.up.sql", "CREATE TABLE half (id INT); INSERT INTO missing VALUES (1);", "pending", "applied"},
		{"down", "0001_half.down.sql", "DROP TABLE half; DROP TABLE missing;", "applied", "pending"},
	} {
		t.Run(tt.command, func(t *testing.T) {
			files := map[string]string{"0001_half.up.sql": "CREATE TABLE half (id INT);", "0001_half.down.sql": "DROP TABLE half;"}
			m := newTestMigrator(t, options, files, "half")
			m.ready(t, tt.command)
			m.write(tt.file, tt.bad)
			if err := m.upOrDown(t.Context(), tt.command); err == nil || !strings.Contains(err.Error(), "missing") {
				t.Fatalf("%s with a bad file: %v, want the error of its second statement", tt.command, err)
			}
			m.write(tt.file, files[tt.file])
			if m.dialect == db.MySQL {
				m.refusesUnfinished(t)
				return
			}
			m.wantStatus(t, tt.before+" 0001_half\n")
			if err := m.upOrDown(t.Context(), tt.command); err != nil {
				t.Errorf("%s again: %v", tt.command, err)
			}
			m.wantStatus(t, tt.after+" 0001_half\n")
		})
	}
}

// refusesUnfinished checks every command after 0001_half did not finish.
func (m *testMigrator) refusesUnfinished(t *testing.T) {
	t.Helper()
	const want = "migration 0001 did not finish: restore the backup"
	for name, err := range map[string]error{
		"up": m.Up(t.Context()), "down": m.Down(t.Context(), 1), "check": m.Check(t.Context()),
	} {
		if err == nil || err.Error() != want {
			t.Errorf("%s after it: %v, want %s", name, err, want)
		}
	}
	m.wantStatus(t, "unfinished 0001_half\n")
}

// TestMigrateCancelDialect cancels a command while the first of its two files runs.
// PostgreSQL rolls the file back. MySQL cannot, so it finishes the file and records it.
// Neither starts the second file.
func TestMigrateCancelDialect(t *testing.T) {
	options := readerDatabase(t)
	sleep := "SELECT SLEEP(2);"
	const finished = "applied 0001_one\npending 0002_two\n" // after up and after down
	want := map[string]string{"up": finished, "down": finished}
	if options.Driver == "postgres" {
		sleep = "SELECT pg_sleep(2);"
		want = map[string]string{
			"up": "pending 0001_one\npending 0002_two\n", "down": "applied 0001_one\napplied 0002_two\n",
		}
	}
	for command, status := range want {
		t.Run(command, func(t *testing.T) {
			const create, drop = "CREATE TABLE one (id INT);", "DROP TABLE two;"
			m := newTestMigrator(t, options, map[string]string{
				"0001_one.up.sql": create, "0001_one.down.sql": "DROP TABLE one;",
				"0002_two.up.sql": "CREATE TABLE two (id INT);", "0002_two.down.sql": drop,
			}, "one", "two")
			m.ready(t, command)
			m.write("0001_one.up.sql", sleep+create)
			m.write("0002_two.down.sql", sleep+drop)
			if err := m.cancelAsleep(t, command); !errors.Is(err, context.Canceled) {
				t.Errorf("%s: %v, want %v", command, err, context.Canceled)
			}
			m.wantStatus(t, status)
			// The status is true: what is left to do works.
			if err := m.Up(t.Context()); err != nil {
				t.Errorf("up after it: %v", err)
			}
		})
	}
}

// cancelAsleep runs command, cancels it once a file sleeps, and returns its error.
func (m *testMigrator) cancelAsleep(t *testing.T, command string) error {
	t.Helper()
	asleep := `SELECT COUNT(*) FROM information_schema.processlist WHERE info LIKE 'SELECT SLEEP%'`
	if m.dialect == db.Postgres {
		asleep = `SELECT COUNT(*) FROM pg_stat_activity
 WHERE state = 'active' AND query LIKE '%pg_sleep%' AND pid <> pg_backend_pid()`
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- m.upOrDown(ctx, command) }()
	for n := 0; n == 0; time.Sleep(20 * time.Millisecond) {
		if len(done) > 0 {
			t.Fatalf("%s ended before it was cancelled: %v", command, <-done)
		}
		if err := m.conn.QueryRowContext(t.Context(), asleep).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	return <-done
}

// readerDatabase returns the database that the TEST_READER_ variables name, or skips
// the test if they are not set.
func readerDatabase(t *testing.T) db.Options {
	t.Helper()
	driver := os.Getenv("TEST_READER_DRIVER")
	if driver == "" {
		t.Skip("set TEST_READER_DRIVER for an empty integration database")
	}
	if driver != "mysql" && driver != "postgres" {
		t.Fatal("TEST_READER_DRIVER must be mysql or postgres")
	}
	return db.Options{
		Driver: driver, Host: "127.0.0.1", Port: os.Getenv("TEST_READER_PORT"),
		Name: "museion_test", User: "museion_test", Password: os.Getenv("TEST_READER_PASSWORD"),
		MultiStatements: true,
	}
}

func rollbackTestSchema(t *testing.T, s *testServer, driver string) {
	t.Helper()
	s.stop()
	migrator, err := migrate.New(s.conn, db.Dialect(driver), migrations.Files, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrator.Down(t.Context(), math.MaxInt); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteBackendDefaults(t *testing.T) {
	s := newTestServer(t)
	s.stop()
	checkBackendDefaults(t, s, db.SQLite)
}

func TestSQLiteBookUIDMigration(t *testing.T) {
	s := newTestServer(t)
	s.stop()
	checkBookUIDMigration(t, s, db.SQLite)
}

func TestSQLiteMoves(t *testing.T) {
	s := newTestServer(t)
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)}), s.login(t, "owner"), 201, nil)
	s.stop() // finishes the cover
	checkMoves(t, s, db.SQLite)
}

func TestSQLiteUserData(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", testEPUB(t)}), token, 201, nil)
	s.stop()
	checkUserData(t, s, db.SQLite, token)
}

// checkUserData saves the progress of user 1 in the uploaded book 1, and lists it in a
// collection, with the statements that check whose the book and the collection are.
func checkUserData(t *testing.T, s *testServer, dialect db.Dialect, token string) {
	t.Helper()
	ctx := t.Context()
	_, uid, err := library.NewService(s.conn, dialect, nil).BookFormat(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	progress := reading.NewRepository(s.conn, dialect)
	save := func(locator, bookUID string) error {
		p, err := reading.NewProgress(1, 1, locator, 0.5, false)
		if err != nil {
			t.Fatal(err)
		}
		return progress.Save(ctx, p, bookUID)
	}
	for _, tt := range []struct {
		locator, uid string
		want         error
	}{
		{"cfi:other", "other", reading.ErrBookNotFound},
		{"cfi:first", uid, nil},
		{"cfi:second", uid, nil},
		{"cfi:other", "other", reading.ErrBookNotFound},
	} {
		if err := save(tt.locator, tt.uid); !errors.Is(err, tt.want) {
			t.Errorf("save %s: %v, want %v", tt.locator, err, tt.want)
		}
	}
	if p, err := progress.Get(ctx, 1, 1); err != nil || p.Locator != "cfi:second" || p.Percent != 0.5 || p.Finished {
		t.Errorf("progress = %+v, %v; want the second save", p, err)
	}

	s.do(t, jsonRequest(t, "POST", "/collections", `{"name":"Mine"}`), token, 201, nil)
	s.do(t, jsonRequest(t, "PUT", "/collections/1/books/1", ""), token, 204, nil)
	collected := collections.NewRepository(s.conn, dialect)
	for user, want := range map[int64]int{1: 1, 2: 0} {
		if ids, err := collected.BookIDs(ctx, user, 1, 10, 0); err != nil || len(ids) != want {
			t.Errorf("user %d sees books %v, %v; want %d", user, ids, err, want)
		}
	}
}

// checkMoves moves the file and the cover of the uploaded book 1, and sets its cover,
// with the conditions that MySQL answers by the number of rows it changed.
func checkMoves(t *testing.T, s *testServer, dialect db.Dialect) {
	t.Helper()
	const local, s3 = storage.BackendLocal, storage.BackendS3
	svc := library.NewService(s.conn, dialect, nil)
	book, err := svc.BookFiles(t.Context(), 1)
	if err != nil || book.CoverKey == "" || book.BookUID == "" {
		t.Fatalf("book = %+v, %v; want one with a cover", book, err)
	}
	other := func(change func(*api.StoredFiles)) api.StoredFiles {
		b := book
		change(&b)
		return b
	}
	ctx := t.Context()
	for _, tt := range []struct {
		name string
		err  error
		want error
	}{
		{"file with another key", svc.MoveFile(ctx, other(func(b *api.StoredFiles) { b.StorageKey = "other" }), s3), api.ErrChanged},
		{"file from another backend", svc.MoveFile(ctx, other(func(b *api.StoredFiles) { b.StorageBackend = s3 }), local), api.ErrChanged},
		{"file of the book before", svc.MoveFile(ctx, other(func(b *api.StoredFiles) { b.BookUID = "other" }), s3), api.ErrChanged},
		{"file of an unknown book", svc.MoveFile(ctx, other(func(b *api.StoredFiles) { b.BookID = 99 }), s3), api.ErrNotFound},
		{"file", svc.MoveFile(ctx, book, s3), nil},
		{"file again", svc.MoveFile(ctx, book, s3), api.ErrChanged},
		{"cover of the book before", svc.MoveCover(ctx, other(func(b *api.StoredFiles) { b.BookUID = "other" }), s3), api.ErrChanged},
		{"cover", svc.MoveCover(ctx, book, s3), nil},
		{"new cover of another uid", svc.SetCover(ctx, 1, "other", "c.jpg", local), api.ErrNotFound},
		{"new cover", svc.SetCover(ctx, 1, book.BookUID, "c.jpg", local), nil},
	} {
		if !errors.Is(tt.err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, tt.err, tt.want)
		}
	}
	want := book
	want.StorageBackend, want.CoverKey = s3, "c.jpg"
	if got, err := svc.BookFiles(ctx, 1); err != nil || got != want {
		t.Errorf("book = %+v, %v; want %+v", got, err, want)
	}
}

// checkBookUIDMigration applies 0011 again on a database that has books, as an
// upgrade does: each one gets its own uid.
func checkBookUIDMigration(t *testing.T, s *testServer, dialect db.Dialect) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := dialect.Exec(t.Context(), s.conn, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	migrate := func(file string) {
		t.Helper()
		schema, err := os.ReadFile(filepath.Join("migrations", string(dialect), file))
		if err != nil {
			t.Fatal(err)
		}
		exec(string(schema))
	}
	migrate("0011_book_uid.down.sql")
	for i := range 50 {
		exec(`INSERT INTO books
 (title,sort_title,slug,isbn,description,language,format,storage_key,series_index,created_at,updated_at)
 VALUES ('Old','Old','old','','','','pdf',?,0,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, fmt.Sprintf("old/%d.pdf", i))
	}
	migrate("0011_book_uid.up.sql")

	var books, uids, shortest int
	if err := s.conn.QueryRowContext(t.Context(), "SELECT COUNT(*), COUNT(DISTINCT uid), MIN(LENGTH(uid)) FROM books").
		Scan(&books, &uids, &shortest); err != nil {
		t.Fatal(err)
	}
	if books < 50 || uids != books || shortest != 32 {
		t.Errorf("%d books have %d uids, the shortest of %d characters; want one of 32 each", books, uids, shortest)
	}
	if _, err := s.conn.ExecContext(t.Context(), "UPDATE books SET uid = 'same'"); !db.IsUniqueViolation(err) {
		t.Errorf("two books with one uid: %v, want a unique violation", err)
	}
}

// Omit all backend fields so the schema supplies the values, even if the
// application normally sets them explicitly on import.
func checkBackendDefaults(t *testing.T, s *testServer, dialect db.Dialect) {
	t.Helper()
	_, err := s.conn.ExecContext(t.Context(), `INSERT INTO books
 (title,sort_title,slug,isbn,description,language,format,storage_key,series_index,created_at,updated_at)
 VALUES ('Example','Example','example','','','','pdf','defaults.pdf',0,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatal(err)
	}
	var file, cover, active string
	err = s.conn.QueryRowContext(t.Context(), `SELECT storage_backend,cover_backend,active_backend
 FROM books CROSS JOIN storage_settings WHERE storage_key='defaults.pdf'`).Scan(&file, &cover, &active)
	if err != nil {
		t.Fatal(err)
	}
	if file != storage.BackendLocal || cover != storage.BackendLocal || active != storage.BackendLocal {
		t.Fatalf("expected local defaults for file, cover and active backend, got %q, %q, %q", file, cover, active)
	}

	// Exercise the paginated move query with the dialect's native placeholders.
	svc := library.NewService(s.conn, dialect, nil)
	files, err := svc.FilesToMove(t.Context(), storage.BackendS3, 0, 1)
	if err != nil || len(files) != 1 || files[0].StorageBackend != storage.BackendLocal {
		t.Fatalf("first page of files to move: %v, %v", files, err)
	}
}
