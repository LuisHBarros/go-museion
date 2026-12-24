package auth

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go-museion/internal/modules/auth/api"
)

func TestUserFromContext(t *testing.T) {
	alice := &User{ID: 1, Username: "alice"}
	tests := []struct {
		name string
		ctx  context.Context
		want *User
	}{
		{"user", context.WithValue(context.Background(), ctxKey{}, alice), alice},
		{"no user", context.Background(), nil},
		{"nil user", context.WithValue(context.Background(), ctxKey{}, (*User)(nil)), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := UserFromContext(tt.ctx)
			if got != tt.want || ok != (tt.want != nil) {
				t.Errorf("UserFromContext = %v, %v; want %v, %v", got, ok, tt.want, tt.want != nil)
			}
		})
	}
}

// newMiddlewareTest returns a handler whose database has the users alice
// (user) and root (sudo), with the session tokens "alice-token",
// "root-token" and "expired-token".
func newMiddlewareTest(t *testing.T) (h *Handler, logs *bytes.Buffer) {
	t.Helper()
	svc := newTestService(t)
	repo := NewRepository(svc.conn, svc.dialect)
	alice := createTestUser(t, repo, "alice", RoleUser)
	root := createTestUser(t, repo, "root", RoleSudo)
	now := time.Now().UTC()
	createTestSession(t, repo, alice.ID, hashToken("alice-token"), now.Add(time.Hour))
	createTestSession(t, repo, root.ID, hashToken("root-token"), now.Add(time.Hour))
	createTestSession(t, repo, alice.ID, hashToken("expired-token"), now.Add(-time.Hour))
	logs = new(bytes.Buffer)
	return NewHandler(svc, slog.New(slog.NewTextHandler(logs, nil))), logs
}

// serve sends a request through the middleware that wrap builds. gotUser is
// the username the wrapped handler saw, or "" if it was not reached.
func serve(t *testing.T, wrap func(http.Handler) http.Handler, authorization string) (rec *httptest.ResponseRecorder, gotUser string) {
	t.Helper()
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := UserFromContext(r.Context())
		if !ok {
			t.Error("handler reached without a user in the context")
			return
		}
		gotUser = u.Username
		w.WriteHeader(http.StatusTeapot)
	})
	req := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec = httptest.NewRecorder()
	wrap(next).ServeHTTP(rec, req)
	return rec, gotUser
}

func TestRequireAuth(t *testing.T) {
	h, _ := newMiddlewareTest(t)
	const missing, invalid = "missing bearer token", "invalid or expired token"
	tests := []struct {
		name          string
		authorization string
		wantUser      string // "" means 401
		wantError     string
	}{
		{"valid token", "Bearer alice-token", "alice", ""},
		{"scheme ignores case", "bearer alice-token", "alice", ""},
		{"extra spaces", "Bearer   alice-token ", "alice", ""},
		{"no header", "", "", missing},
		{"scheme only", "Bearer", "", missing},
		{"empty token", "Bearer  ", "", missing},
		{"other scheme", "Basic alice-token", "", missing},
		{"token without scheme", "alice-token", "", missing},
		{"unknown token", "Bearer unknown", "", invalid},
		{"expired token", "Bearer expired-token", "", invalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec, user := serve(t, h.RequireAuth, tt.authorization)
			if user != tt.wantUser {
				t.Errorf("handler saw user %q, want %q", user, tt.wantUser)
			}
			if tt.wantUser != "" {
				if rec.Code != http.StatusTeapot {
					t.Errorf("status = %d, want the handler's %d", rec.Code, http.StatusTeapot)
				}
				return
			}
			checkUnauthorized(t, rec, tt.wantError)
		})
	}
}

// checkUnauthorized checks for a 401 with a Bearer challenge and this error.
func checkUnauthorized(t *testing.T, rec *httptest.ResponseRecorder, wantError string) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); !strings.HasPrefix(got, "Bearer ") {
		t.Errorf("WWW-Authenticate = %q, want a Bearer challenge", got)
	}
	if !strings.Contains(rec.Body.String(), wantError) {
		t.Errorf("body = %s, want it to contain %q", rec.Body, wantError)
	}
}

// A database failure is a 500, not a 401, and its details are only logged.
func TestRequireAuthDatabaseError(t *testing.T) {
	h, logs := newMiddlewareTest(t)
	dropSessions(t, h.svc)

	rec, user := serve(t, h.RequireAuth, "Bearer alice-token")
	if user != "" {
		t.Errorf("handler was reached as %q", user)
	}
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"error":"internal error"}` {
		t.Errorf("body = %s, want a generic error", got)
	}
	if !strings.Contains(logs.String(), "query session: ") {
		t.Errorf("the cause was not logged:\n%s", logs)
	}
}

func TestRequireRole(t *testing.T) {
	h, _ := newMiddlewareTest(t)
	tests := []struct {
		name          string
		role          Role
		authorization string
		wantUser      string
		wantStatus    int
	}{
		{"user on user route", RoleUser, "Bearer alice-token", "alice", http.StatusTeapot},
		{"sudo on user route", RoleUser, "Bearer root-token", "root", http.StatusTeapot},
		{"sudo on sudo route", RoleSudo, "Bearer root-token", "root", http.StatusTeapot},
		{"user on sudo route", RoleSudo, "Bearer alice-token", "", http.StatusForbidden},
		{"no token", RoleSudo, "", "", http.StatusUnauthorized},
		{"expired token", RoleUser, "Bearer expired-token", "", http.StatusUnauthorized},
		// A typo in the route's role must lock everyone out.
		{"unknown required role", "admin", "Bearer root-token", "", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wrap := func(next http.Handler) http.Handler { return h.RequireRole(tt.role, next) }
			rec, user := serve(t, wrap, tt.authorization)
			if user != tt.wantUser || rec.Code != tt.wantStatus {
				t.Errorf("got user %q, status %d; want %q, %d", user, rec.Code, tt.wantUser, tt.wantStatus)
			}
		})
	}
}

func TestRequireAuthSetsPrincipal(t *testing.T) {
	h, _ := newMiddlewareTest(t)
	if p, ok := api.PrincipalFrom(t.Context()); ok {
		t.Errorf("principal without a login: %+v", p)
	}
	for token, want := range map[string]string{"alice-token": "alice user", "root-token": "root sudo"} {
		var got string
		next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			p, ok := api.PrincipalFrom(r.Context())
			user, _ := UserFromContext(r.Context())
			if !ok || p.UserID != user.ID {
				t.Errorf("principal = %+v, %v; want user %d", p, ok, user.ID)
			}
			got = user.Username + " " + p.Role
		})
		req := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		h.RequireAuth(next).ServeHTTP(httptest.NewRecorder(), req)
		if got != want {
			t.Errorf("%s: got %q, want %q", token, got, want)
		}
	}
}
