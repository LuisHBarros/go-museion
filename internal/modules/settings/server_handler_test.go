package settings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go-museion/internal/platform/db/dbtest"
)

// fakeUsers is the auth service for GET /setup.
type fakeUsers struct {
	mu  sync.Mutex
	has bool
	err error
}

func (f *fakeUsers) HasUsers(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.has, f.err
}

func (f *fakeUsers) set(has bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.has, f.err = has, err
}

type serverAPI struct {
	opts  *ServerOptions
	users *fakeUsers
	mux   *http.ServeMux
}

var testEnvDefaults = EnvDefaults{UploadMaxMB: 500, ScanInterval: 6 * time.Hour}

func newServerAPI(t *testing.T) *serverAPI {
	t.Helper()
	conn, dialect := dbtest.Open(t)
	opts, err := NewServerOptions(t.Context(), conn, dialect, testEnvDefaults)
	if err != nil {
		t.Fatal(err)
	}
	a := &serverAPI{opts: opts, users: &fakeUsers{}, mux: http.NewServeMux()}
	requireSudo := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Sudo") == "" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r.WithContext(withSudo(r.Context())))
		})
	}
	NewServerHandler(opts, a.users, discard).Routes(a.mux, requireSudo)
	return a
}

// do sends a request, as sudo if sudo, checks the status and decodes the answer
// into dst, which may be nil. It returns the recorder.
func (a *serverAPI) do(t *testing.T, method, path, body string, sudo bool, wantStatus int, dst any) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if sudo {
		req.Header.Set("X-Sudo", "1")
	}
	a.mux.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body, wantStatus)
	}
	if dst != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
			t.Fatalf("%s %s: decode %s: %v", method, path, rec.Body, err)
		}
	}
	return rec
}

const validServerBody = `{"server_name":"Home","registration_mode":"open","upload_max_mb":100,
	"scan_interval_minutes":60,"session_ttl_hours":24,"login_max_attempts":5,"login_lockout_minutes":15,"cleanup_interval_hours":48,"comic_memory_mb":300}`

func TestSetup(t *testing.T) {
	a := newServerAPI(t)
	var got setupResponse
	rec := a.do(t, "GET", "/setup", "", false, http.StatusOK, &got)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if got != (setupResponse{NeedsSetup: true, SetupTokenRequired: true, ServerName: "Museion", RegistrationOpen: true}) {
		t.Errorf("fresh database: %+v", got)
	}

	// Once a user exists, registration follows the saved mode: closed by default.
	a.users.set(true, nil)
	a.do(t, "GET", "/setup", "", false, http.StatusOK, &got)
	if got != (setupResponse{NeedsSetup: false, ServerName: "Museion", RegistrationOpen: false}) {
		t.Errorf("with a user: %+v", got)
	}

	a.do(t, "PUT", "/settings/server", validServerBody, true, http.StatusOK, nil)
	a.do(t, "GET", "/setup", "", false, http.StatusOK, &got)
	if got != (setupResponse{NeedsSetup: false, ServerName: "Home", RegistrationOpen: true}) {
		t.Errorf("after opening: %+v", got)
	}
}

func TestSetupError(t *testing.T) {
	a := newServerAPI(t)
	a.users.set(false, errors.New("database down"))
	var got map[string]string
	a.do(t, "GET", "/setup", "", false, http.StatusInternalServerError, &got)
	if got["error"] != "internal error" {
		t.Errorf("error = %q", got["error"])
	}
}

func TestServerOptionsNeedSudo(t *testing.T) {
	a := newServerAPI(t)
	before := a.opts.Current()
	a.do(t, "GET", "/settings/server", "", false, http.StatusForbidden, nil)
	a.do(t, "PUT", "/settings/server", validServerBody, false, http.StatusForbidden, nil)
	if got := a.opts.Current(); got != before {
		t.Errorf("options changed without sudo: %+v", got)
	}
}

func TestServerOptionsGetAndPut(t *testing.T) {
	a := newServerAPI(t)
	var got serverOptionsResponse
	a.do(t, "GET", "/settings/server", "", true, http.StatusOK, &got)
	if got.ServerName != "Museion" || got.RegistrationMode != RegistrationClosed ||
		got.UploadMaxMB != nil || got.UploadMaxMBEffective != 500 || got.UploadMaxMBCeiling != 500 ||
		got.ScanIntervalMinutes != nil || got.ScanIntervalMinutesEffective != 360 ||
		got.SessionTTLHours != 3 || got.LoginMaxAttempts != 5 || got.LoginLockoutMinutes != 15 || got.UpdatedAt.IsZero() {
		t.Errorf("GET = %+v", got)
	}

	a.do(t, "PUT", "/settings/server", validServerBody, true, http.StatusOK, &got)
	if got.ServerName != "Home" || got.RegistrationMode != RegistrationOpen ||
		got.UploadMaxMB == nil || *got.UploadMaxMB != 100 || got.UploadMaxMBEffective != 100 ||
		got.ScanIntervalMinutes == nil || *got.ScanIntervalMinutes != 60 || got.ScanIntervalMinutesEffective != 60 ||
		got.SessionTTLHours != 24 || got.CleanupIntervalHours != 48 || got.ComicMemoryMB != 300 {
		t.Errorf("PUT = %+v", got)
	}
	// In effect at once.
	if cur := a.opts.Current(); cur.UploadMaxBytes != 100<<20 || cur.ScanInterval != time.Hour ||
		cur.SessionTTL != 24*time.Hour || !cur.RegistrationOpen || cur.CleanupInterval != 48*time.Hour || cur.ServerName != "Home" ||
		cur.ComicMemoryBytes != 300<<20 {
		t.Errorf("Current = %+v", cur)
	}

	// null, and omitted, mean the environment's value.
	for _, body := range []string{
		`{"server_name":"Home","registration_mode":"open","upload_max_mb":null,"scan_interval_minutes":null,
			"session_ttl_hours":24,"login_max_attempts":5,"login_lockout_minutes":15}`,
		`{"server_name":"Home","registration_mode":"open","session_ttl_hours":24,"login_max_attempts":5,"login_lockout_minutes":15}`,
	} {
		got = serverOptionsResponse{}
		a.do(t, "PUT", "/settings/server", body, true, http.StatusOK, &got)
		if got.ComicMemoryMB != 200 || got.UploadMaxMB != nil || got.UploadMaxMBEffective != 500 ||
			got.ScanIntervalMinutes != nil || got.ScanIntervalMinutesEffective != 360 {
			t.Errorf("PUT %s = %+v", body, got)
		}
		if cur := a.opts.Current(); cur.UploadMaxBytes != 500<<20 || cur.ScanInterval != 6*time.Hour {
			t.Errorf("Current = %+v", cur)
		}
	}
	var raw map[string]json.RawMessage
	a.do(t, "GET", "/settings/server", "", true, http.StatusOK, &raw)
	if string(raw["upload_max_mb"]) != "null" || string(raw["scan_interval_minutes"]) != "null" {
		t.Errorf("GET upload_max_mb = %s, scan_interval_minutes = %s, want null", raw["upload_max_mb"], raw["scan_interval_minutes"])
	}
}

func TestServerOptionsPutInvalid(t *testing.T) {
	a := newServerAPI(t)
	before := a.opts.Current()
	tests := []struct {
		old, new, field string
	}{
		{`"server_name":"Home"`, `"server_name":"  "`, "server_name"},
		{`"registration_mode":"open"`, `"registration_mode":"invite"`, "registration_mode"},
		{`"upload_max_mb":100`, `"upload_max_mb":501`, "upload_max_mb"}, // above UPLOAD_MAX_MB
		{`"upload_max_mb":100`, `"upload_max_mb":0`, "upload_max_mb"},
		{`"scan_interval_minutes":60`, `"scan_interval_minutes":5`, "scan_interval_minutes"},
		{`"session_ttl_hours":24`, `"session_ttl_hours":0`, "session_ttl_hours"},
		{`"login_max_attempts":5`, `"login_max_attempts":100`, "login_max_attempts"},
		{`"login_lockout_minutes":15`, `"login_lockout_minutes":0`, "login_lockout_minutes"},
	}
	for _, tt := range tests {
		body := strings.Replace(validServerBody, tt.old, tt.new, 1)
		var got map[string]string
		a.do(t, "PUT", "/settings/server", body, true, http.StatusBadRequest, &got)
		if !strings.HasPrefix(got["error"], tt.field+" ") {
			t.Errorf("%s: error = %q, want it to name %s", tt.new, got["error"], tt.field)
		}
	}
	var got map[string]string
	a.do(t, "PUT", "/settings/server", strings.Replace(validServerBody, `"upload_max_mb":100`, `"upload_max_mb":501`, 1),
		true, http.StatusBadRequest, &got)
	if !strings.Contains(got["error"], "500") {
		t.Errorf("error = %q, want the ceiling", got["error"])
	}
	a.do(t, "PUT", "/settings/server", `{"server_name":"Home","unknown":1}`, true, http.StatusBadRequest, nil)
	if cur := a.opts.Current(); cur != before {
		t.Errorf("options changed: %+v", cur)
	}
}
