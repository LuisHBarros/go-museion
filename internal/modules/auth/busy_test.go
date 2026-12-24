package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go-museion/internal/platform/apitest"
	"go-museion/internal/platform/limit"
)

// takeHashes leaves no free slot for hashing, and does not wait for one, until the
// function it returns is called.
func takeHashes(t *testing.T, svc *Service) (giveBack func()) {
	t.Helper()
	svc.hashes = limit.New(1, 0)
	release, err := svc.hashes.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func TestHashesAreLimited(t *testing.T) {
	h, _ := newMiddlewareTest(t)
	svc := h.svc
	registerTestUser(t, svc, "robert")
	giveBack := takeHashes(t, svc)

	// More often than the lockout allows failures: being busy is not one.
	for range 10 {
		if _, _, err := svc.Login(t.Context(), "robert", testPassword, testIP); !errors.Is(err, limit.ErrBusy) {
			t.Fatalf("Login = %v, want ErrBusy", err)
		}
	}
	if _, err := svc.Register(t.Context(), "carol", "carol@example.com", testPassword, ""); !errors.Is(err, limit.ErrBusy) {
		t.Errorf("Register = %v, want ErrBusy", err)
	}
	mux := http.NewServeMux()
	h.Routes(mux)
	const password = `"password":"` + testPassword + `"`
	for request, body := range map[string]string{
		"POST /auth/register":          `{"username":"carol","email":"carol@example.com",` + password + `}`,
		"POST /auth/login":             `{"username":"robert",` + password + `}`,
		"POST /auth/password":          `{"current_password":"` + testPassword + `","new_password":"another-password-2!"}`,
		"POST /admin/users":            `{"username":"carol","email":"carol@example.com",` + password + `,"role":"user"}`,
		"POST /admin/users/1/password": `{` + password + `}`,
	} {
		method, path, _ := strings.Cut(request, " ")
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer root-token")
		rec := apitest.Serve(t, mux, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s = %d %s with Retry-After %q, want 503 with one", request, rec.Code, rec.Body, rec.Header().Get("Retry-After"))
		}
	}

	giveBack()
	if _, _, err := svc.Login(t.Context(), "robert", testPassword, testIP); err != nil {
		t.Errorf("once a slot is free: %v", err)
	}
}

// A client that is locked out must not take a slot.
func TestLockoutComesBeforeTheHash(t *testing.T) {
	svc := newTestService(t)
	registerTestUser(t, svc, "robert")
	for range testOptions(svc).Current().LoginMaxAttempts {
		if _, _, err := svc.Login(t.Context(), "robert", "wrong-password-1!", testIP); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	defer takeHashes(t, svc)()
	if _, _, err := svc.Login(t.Context(), "robert", testPassword, testIP); !errors.Is(err, ErrTooManyAttempts) {
		t.Errorf("Login = %v, want ErrTooManyAttempts", err)
	}
}
