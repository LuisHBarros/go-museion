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

	"go-museion/internal/platform/db"
)

// api sends requests to the library endpoints, on an empty SQLite database and
// without guards.
type api struct {
	conn *sql.DB
	mux  *http.ServeMux
}

func newTestAPI(t *testing.T) *api {
	t.Helper()
	// Through db.Open, which is what turns foreign keys on.
	conn, dialect, err := db.Open(t.Context(), db.Options{
		Driver: "sqlite", Name: filepath.Join(t.TempDir(), "test.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	schema, err := os.ReadFile("../../../migrations/sqlite/0002_library.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), string(schema)); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	mux := http.NewServeMux()
	open := func(next http.Handler) http.Handler { return next }
	NewHandler(NewService(conn, dialect), slog.New(slog.DiscardHandler)).Routes(mux, open, open)
	return &api{conn: conn, mux: mux}
}

// do sends a request, checks the status and decodes the answer into dst, which
// may be nil. It returns the raw body.
func (a *api) do(t *testing.T, method, path, body string, wantStatus int, dst any) string {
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
func (a *api) fails(t *testing.T, method, path, body string, wantStatus int, wantError string) {
	t.Helper()
	var got map[string]string
	a.do(t, method, path, body, wantStatus, &got)
	if got["error"] != wantError {
		t.Errorf("%s %s error = %q, want %q", method, path, got["error"], wantError)
	}
}
