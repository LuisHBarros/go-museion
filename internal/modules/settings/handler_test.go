package settings

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/apitest"
	"go-museion/internal/platform/storage"
)

// testAPI sends requests to the settings endpoints. Only requests with the header
// X-Sudo get past the guard.
type testAPI struct {
	*testEnv
	mux *http.ServeMux
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	e := newTestEnv(t)
	mux := http.NewServeMux()
	requireSudo := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Sudo") == "" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r.WithContext(withSudo(r.Context())))
		})
	}
	NewHandler(e.svc, discard).Routes(mux, requireSudo)
	return &testAPI{testEnv: e, mux: mux}
}

// do sends a request as sudo, checks the status and decodes the answer into dst,
// which may be nil. It returns the raw body.
func (a *testAPI) do(t *testing.T, method, path, body string, wantStatus int, dst any) string {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, "/settings/"+path, strings.NewReader(body))
	req.Header.Set("X-Sudo", "1")
	rec := apitest.Serve(t, a.mux, req)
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

// fails is do for a request that must answer {"error": ...} containing wantError.
func (a *testAPI) fails(t *testing.T, method, path, body string, wantStatus int, wantError string) {
	t.Helper()
	var got map[string]string
	a.do(t, method, path, body, wantStatus, &got)
	if !strings.Contains(got["error"], wantError) {
		t.Errorf("%s %s error = %q, want it to contain %q", method, path, got["error"], wantError)
	}
}

func TestHandlerNeedsSudo(t *testing.T) {
	a := newTestAPI(t)
	for _, route := range []string{
		"GET storage", "PUT storage", "POST storage/migrate", "GET storage/migrate", "DELETE storage/migrate",
		"POST storage/cleanup", "GET storage/cleanup",
	} {
		method, path, _ := strings.Cut(route, " ")
		rec := httptest.NewRecorder()
		a.mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, "/settings/"+path, strings.NewReader("{}")))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s without sudo = %d, want 403", route, rec.Code)
		}
	}
}

func TestHandlerGetAndUpdate(t *testing.T) {
	a := newTestAPI(t)
	var got storageResponse
	body := a.do(t, "GET", "storage", "", http.StatusOK, &got)
	if got.ActiveBackend != storage.BackendLocal || got.BackendInUse != storage.BackendLocal ||
		!got.S3CredentialsAvailable || got.UpdatedAt.IsZero() {
		t.Errorf("GET = %s", body)
	}

	body = a.do(t, "PUT", "storage",
		`{"active_backend":"s3","s3":{"bucket":"books","region":"eu-west-1","endpoint":"http://minio:9000","prefix":"museion","path_style":true}}`,
		http.StatusOK, &got)
	want := s3JSON{Bucket: "books", Region: "eu-west-1", Endpoint: "http://minio:9000", Prefix: "museion", PathStyle: true}
	if got.ActiveBackend != storage.BackendS3 || got.BackendInUse != storage.BackendS3 || got.S3 != want {
		t.Errorf("PUT = %s", body)
	}

	// Only these keys, and no secret.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &keys); err != nil {
		t.Fatal(err)
	}
	wantKeys := []string{"active_backend", "backend_in_use", "s3", "s3_credentials_available", "updated_at"}
	if gotKeys := slices.Sorted(func(yield func(string) bool) {
		for k := range keys {
			if !yield(k) {
				return
			}
		}
	}); !slices.Equal(gotKeys, wantKeys) {
		t.Errorf("keys = %v, want %v", gotKeys, wantKeys)
	}
	for _, secret := range []string{"secret", "access_key", "password", "token"} {
		if strings.Contains(strings.ToLower(body), secret) {
			t.Errorf("answer mentions %q: %s", secret, body)
		}
	}
}

func TestHandlerUpdateErrors(t *testing.T) {
	a := newTestAPI(t)
	a.fails(t, "PUT", "storage", `{"active_backend":"local","s3":{"bucket":"b","secret_access_key":"x"}}`,
		http.StatusBadRequest, "invalid JSON body")
	a.fails(t, "PUT", "storage", `{"active_backend":"nas"}`, http.StatusBadRequest, "active_backend must be local or s3")
	a.fails(t, "PUT", "storage", `{"active_backend":"s3"}`, http.StatusBadRequest, "s3.bucket is required")

	a.setCredentials(false)
	a.fails(t, "PUT", "storage", `{"active_backend":"s3","s3":{"bucket":"b"}}`, http.StatusConflict, "no S3 credentials")
	a.setCredentials(true)
	a.s3.checkErr = errors.New("AccessDenied")
	a.fails(t, "PUT", "storage", `{"active_backend":"s3","s3":{"bucket":"b"}}`, http.StatusBadRequest, "AccessDenied")
	a.s3.checkErr = nil

	a.do(t, "PUT", "storage", `{"active_backend":"s3","s3":{"bucket":"b"}}`, http.StatusOK, nil)
	a.catalog.add(api.StoredFiles{BookID: 1, StorageKey: "a.epub", StorageBackend: api.BackendS3})
	a.fails(t, "PUT", "storage", `{"active_backend":"local"}`, http.StatusConflict, "make local active before removing")
	a.fails(t, "PUT", "storage", `{"active_backend":"s3","s3":{"bucket":"c"}}`, http.StatusConflict, "files are stored on S3")

	_ = a.conn.Close()
	a.fails(t, "GET", "storage", "", http.StatusInternalServerError, "internal error")
}

func TestHandlerShowsStartupProblem(t *testing.T) {
	a := newTestAPI(t)
	saveDirectly(t, a.testEnv, StorageSettings{ActiveBackend: storage.BackendS3, S3: S3Settings{Bucket: "b"}})
	a.s3.checkErr = errors.New("connection refused")
	if err := a.svc.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	var got storageResponse
	a.do(t, "GET", "storage", "", http.StatusOK, &got)
	if got.ActiveBackend != storage.BackendS3 || got.BackendInUse != storage.BackendLocal || !strings.Contains(got.S3Error, "connection refused") {
		t.Errorf("GET = %+v", got)
	}
}

func TestHandlerMove(t *testing.T) {
	a := newTestAPI(t)
	a.fails(t, "POST", "storage/migrate", `{"target":"s3"}`, http.StatusConflict, "only be moved to the active backend")
	a.fails(t, "POST", "storage/migrate", `{"target":"nas"}`, http.StatusBadRequest, "target must be local or s3")
	a.fails(t, "POST", "storage/migrate", `{"to":"s3"}`, http.StatusBadRequest, "invalid JSON body")
	a.fails(t, "DELETE", "storage/migrate", "", http.StatusConflict, "no move is running")

	var status MoveStatus
	a.do(t, "GET", "storage/migrate", "", http.StatusOK, &status)
	if status.State != MoveIdle {
		t.Errorf("status before any move = %+v", status)
	}

	a.configureS3(t, true)
	addBook(t, a.testEnv, 1, a.local)
	addBook(t, a.testEnv, 2, a.local)
	startGated(t, a.testEnv) // started through the service; now the HTTP side
	a.fails(t, "POST", "storage/migrate", `{"target":"s3"}`, http.StatusConflict, "files are being moved")
	a.fails(t, "PUT", "storage", `{"active_backend":"local"}`, http.StatusConflict, "files are being moved")
	a.do(t, "GET", "storage/migrate", "", http.StatusOK, &status)
	if status.State != MoveRunning || status.Target != storage.BackendS3 || status.Total != 2 {
		t.Errorf("running status = %+v", status)
	}
	a.do(t, "DELETE", "storage/migrate", "", http.StatusOK, &status)
	if status.State != MoveCancelled || status.FinishedAt == nil {
		t.Errorf("cancelled status = %+v", status)
	}

	if err := a.registry.Set(storage.BackendS3, a.s3); err != nil {
		t.Fatal(err)
	}
	a.do(t, "POST", "storage/migrate", `{"target":"s3"}`, http.StatusAccepted, &status)
	if status.State != MoveRunning || status.StartedAt == nil {
		t.Errorf("started status = %+v", status)
	}
	if got := waitMove(t, a.svc.mover); got.State != MoveDone || got.Moved != 1 {
		t.Errorf("final status = %+v", got)
	}

	a.svc.mover.Stop()
	a.fails(t, "POST", "storage/migrate", `{"target":"s3"}`, http.StatusServiceUnavailable, "shutting down")
}
