package library

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

// testAPI sends requests to the library endpoints, on an empty SQLite database and
// without guards.
type testAPI struct {
	conn *sql.DB
	svc  *Service
	mux  *http.ServeMux
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	// Through db.Open, which is what turns foreign keys on.
	conn, dialect, err := db.Open(t.Context(), db.Options{
		Driver: "sqlite", Name: filepath.Join(t.TempDir(), "test.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	migrate(t, conn, "0002_library.up.sql", "0003_ingest.up.sql", "0004_storage.up.sql", "0007_book_search.up.sql",
		"0011_book_uid.up.sql")
	svc := NewService(conn, dialect, nil)
	mux := http.NewServeMux()
	open := func(next http.Handler) http.Handler { return next }
	NewHandler(svc, slog.New(slog.DiscardHandler)).Routes(mux, open, open)
	return &testAPI{conn: conn, svc: svc, mux: mux}
}

// migrate runs these SQLite migration files, in order.
func migrate(t *testing.T, conn *sql.DB, files ...string) {
	t.Helper()
	for _, f := range files {
		body, err := os.ReadFile(filepath.Join("../../../migrations/sqlite", f))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(t.Context(), string(body)); err != nil {
			t.Fatalf("apply %s: %v", f, err)
		}
	}
}

// uid returns the uid of the book with this id.
func (a *testAPI) uid(t *testing.T, id int64) string {
	t.Helper()
	uid, err := a.svc.BookUID(t.Context(), id)
	if err != nil || uid == "" {
		t.Fatalf("uid of book %d = %q, %v", id, uid, err)
	}
	return uid
}

// files returns where the file and the cover of the book are.
func (a *testAPI) files(t *testing.T, id int64) api.StoredFiles {
	t.Helper()
	f, err := a.svc.BookFiles(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// do sends a request, checks the status and decodes the answer into dst, which
// may be nil. It returns the raw body.
func (a *testAPI) do(t *testing.T, method, path, body string, wantStatus int, dst any) string {
	t.Helper()
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, "/library/"+path, strings.NewReader(body)))
	got := rec.Body.String()
	if rec.Code != wantStatus {
		t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, got, wantStatus)
	}
	if dst != nil {
		if err := json.Unmarshal([]byte(got), dst); err != nil {
			t.Fatalf("%s %s: decode %s: %v", method, path, got, err)
		}
	}
	return got
}

// fails is do for a request that must answer {"error": wantError}.
func (a *testAPI) fails(t *testing.T, method, path, body string, wantStatus int, wantError string) {
	t.Helper()
	var got map[string]string
	a.do(t, method, path, body, wantStatus, &got)
	if got["error"] != wantError {
		t.Errorf("%s %s error = %q, want %q", method, path, got["error"], wantError)
	}
}
