package main

import (
	"context"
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

	"go-museion/internal/modules/library"
	"go-museion/internal/modules/library/api"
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
	type step struct {
		name string
		err  error
		want error
	}
	ctx := t.Context()
	for _, tt := range []step{
		{"file with another key", svc.MoveFile(ctx, 1, "other", local, s3), api.ErrChanged},
		{"file from another backend", svc.MoveFile(ctx, 1, book.StorageKey, s3, local), api.ErrChanged},
		{"file of an unknown book", svc.MoveFile(ctx, 99, book.StorageKey, local, s3), api.ErrNotFound},
		{"file", svc.MoveFile(ctx, 1, book.StorageKey, local, s3), nil},
		{"file again", svc.MoveFile(ctx, 1, book.StorageKey, local, s3), api.ErrChanged},
		{"cover", svc.MoveCover(ctx, 1, book.CoverKey, local, s3), nil},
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
