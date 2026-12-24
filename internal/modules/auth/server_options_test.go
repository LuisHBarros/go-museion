package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
)

func closeRegistration(o *settingsapi.ServerOptions) { o.RegistrationOpen = false }

func TestRegisterFollowsRegistrationMode(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	testOptions(svc).set(closeRegistration)

	// The setup token is enough for the first account, even while registration is closed.
	first, err := svc.Register(ctx, "owner", "owner@example.com", testPassword, testSetupToken)
	if err != nil {
		t.Fatalf("first registration: %v", err)
	}
	if first.Role != RoleSudo {
		t.Errorf("first user role = %v, want %v", first.Role, RoleSudo)
	}

	if u, err := svc.Register(ctx, "reader", "reader@example.com", testPassword, testSetupToken); u != nil || !errors.Is(err, ErrRegistrationClosed) {
		t.Fatalf("second registration while closed = %v, %v; want ErrRegistrationClosed", u, err)
	}

	testOptions(svc).set(func(o *settingsapi.ServerOptions) { o.RegistrationOpen = true })
	second, err := svc.Register(ctx, "reader", "reader@example.com", testPassword, testSetupToken)
	if err != nil {
		t.Fatalf("second registration while open: %v", err)
	}
	if second.Role != RoleUser {
		t.Errorf("second user role = %v, want %v", second.Role, RoleUser)
	}
}

func TestRegisterClosedIsForbidden(t *testing.T) {
	svc := newTestService(t)
	registerTestUser(t, svc, "owner")
	testOptions(svc).set(closeRegistration)
	mux := http.NewServeMux()
	NewHandler(svc, slog.New(slog.DiscardHandler)).Routes(mux)

	body := `{"username":"reader","email":"reader@example.com","password":"` + testPassword + `"}`
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "POST", "/auth/register", strings.NewReader(body)))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "registration is closed") {
		t.Errorf("status = %d, body = %s; want 403 registration is closed", rec.Code, rec.Body)
	}
}

func TestLoginUsesSessionTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		svc := newTestService(t)
		repo := NewRepository(svc.conn, svc.dialect)
		registerTestUser(t, svc, "alice")

		oldToken, oldSession, err := svc.Login(ctx, "alice", testPassword, testIP)
		if err != nil {
			t.Fatal(err)
		}
		if want := time.Now().Add(testSessionTTL); !oldSession.ExpiresAt.Equal(want) {
			t.Errorf("first session expires at %v, want %v", oldSession.ExpiresAt, want)
		}

		testOptions(svc).set(func(o *settingsapi.ServerOptions) { o.SessionTTL = 24 * time.Hour })
		_, newSession, err := svc.Login(ctx, "alice", testPassword, testIP)
		if err != nil {
			t.Fatal(err)
		}
		if want := time.Now().Add(24 * time.Hour); !newSession.ExpiresAt.Equal(want) {
			t.Errorf("new session expires at %v, want %v", newSession.ExpiresAt, want)
		}

		// The session opened before the change keeps its expiry.
		stored, err := repo.GetSession(ctx, hashToken(oldToken))
		if err != nil {
			t.Fatal(err)
		}
		if !stored.ExpiresAt.Equal(oldSession.ExpiresAt) {
			t.Errorf("old session expires at %v, want %v", stored.ExpiresAt, oldSession.ExpiresAt)
		}
	})
}

// A closed registration answers ErrRegistrationClosed even for a taken
// username or email, so it cannot be used to find out which accounts exist.
func TestRegisterClosedHidesTakenAccounts(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	registerTestUser(t, svc, "owner")
	testOptions(svc).set(closeRegistration)

	for _, c := range []struct{ username, email string }{
		{"owner", "new@example.com"},      // taken username
		{"newcomer", "owner@example.com"}, // taken email
		{"newcomer", "new@example.com"},   // nothing taken
	} {
		if _, err := svc.Register(ctx, c.username, c.email, testPassword, testSetupToken); !errors.Is(err, ErrRegistrationClosed) {
			t.Errorf("Register(%q, %q) = %v, want ErrRegistrationClosed", c.username, c.email, err)
		}
	}
}
