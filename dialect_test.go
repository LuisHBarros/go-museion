package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go-museion/internal/platform/db"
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
