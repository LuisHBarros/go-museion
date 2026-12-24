package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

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
	rec := httptest.NewRecorder()
	h.fail(rec, httptest.NewRequestWithContext(t.Context(), "POST", "/auth/login", nil), limit.ErrBusy)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Errorf("answer = %d with Retry-After %q, want 503 with one", rec.Code, rec.Header().Get("Retry-After"))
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
