package auth

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegisterLengthErrors(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(newTestService(t), slog.New(slog.DiscardHandler)).Routes(mux)

	tests := []struct {
		name, username, email, want string
	}{
		{"short username", "abc", "alice@example.com", "username is too short"},
		{"long username", strings.Repeat("a", maxUsernameLength+1), "alice@example.com", "username is too long"},
		{"short email", "alice", "a@b.co", "email is too short"},
		{"long email", "alice", strings.Repeat("a", maxEmailLength) + "@example.com", "email is too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := json.Marshal(registerRequest{tt.username, tt.email, "some-password-1!"})
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "POST", "/auth/register", strings.NewReader(string(body))))
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if !strings.Contains(rec.Body.String(), tt.want) {
				t.Errorf("body = %s, want it to contain %q", rec.Body, tt.want)
			}
		})
	}
}

func TestRegisterDuplicateIsConflict(t *testing.T) {
	svc := newTestService(t)
	registerTestUser(t, svc, "alice")
	mux := http.NewServeMux()
	NewHandler(svc, slog.New(slog.DiscardHandler)).Routes(mux)

	body := `{"username":"alice","email":"other@example.com","password":"` + testPassword + `"}`
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "POST", "/auth/register", strings.NewReader(body)))
	if rec.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409; body = %s", rec.Code, rec.Body)
	}
}
