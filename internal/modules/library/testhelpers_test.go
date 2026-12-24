package library

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/apitest"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/db/dbtest"
	"go-museion/internal/platform/storage"
)

// testAPI sends requests to the library endpoints, on an empty database and
// without guards.
type testAPI struct {
	conn    *sql.DB
	dialect db.Dialect
	svc     *Service
	mux     *http.ServeMux
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	conn, dialect := dbtest.Open(t)
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s3, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stores := storage.NewRegistry(local)
	if err := stores.Set(storage.BackendS3, s3); err != nil {
		t.Fatal(err)
	}
	svc := NewService(conn, dialect, stores, slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	open := func(next http.Handler) http.Handler { return next }
	NewHandler(svc, slog.New(slog.DiscardHandler), nil).Routes(mux, open, open)
	return &testAPI{conn: conn, dialect: dialect, svc: svc, mux: mux}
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
	rec := apitest.Serve(t, a.mux, httptest.NewRequestWithContext(t.Context(), method, "/library/"+path, strings.NewReader(body)))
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

// bookColumns returns the columns of the table books.
func (a *testAPI) bookColumns(t *testing.T) []string {
	t.Helper()
	rows, err := a.conn.QueryContext(t.Context(), "SELECT * FROM books WHERE 1 = 0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return columns
}
