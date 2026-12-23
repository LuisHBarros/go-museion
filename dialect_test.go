package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go-museion/internal/modules/library"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/storage"
)

// TestReaderDialect requires a dedicated empty test database. The
// SQLite suite uses a fresh file for every test by default.
func TestReaderDialect(t *testing.T) {
	driver := os.Getenv("TEST_READER_DRIVER")
	if driver == "" {
		t.Skip("set TEST_READER_DRIVER for an empty integration database")
	}
	if driver != "mysql" && driver != "postgres" {
		t.Fatal("TEST_READER_DRIVER must be mysql or postgres")
	}
	s := newTestServerOn(t, db.Options{
		Driver: driver, Host: "127.0.0.1", Port: os.Getenv("TEST_READER_PORT"),
		Name: "museion_test", User: "museion_test", Password: os.Getenv("TEST_READER_PASSWORD"),
		MultiStatements: true,
	})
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
	checkBackendDefaults(t, s, db.Dialect(driver))
	checkBookUIDMigration(t, s, db.Dialect(driver))
}

func rollbackTestSchema(t *testing.T, s *testServer, driver string) {
	t.Helper()
	s.stop()
	paths, err := filepath.Glob(filepath.Join("migrations", driver, "*.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range slices.Backward(paths) {
		schema, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.conn.ExecContext(t.Context(), string(schema)); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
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
