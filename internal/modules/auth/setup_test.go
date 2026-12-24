package auth

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"go-museion/internal/platform/db"
)

// testSetupToken is the setup token of the services that newTestService returns.
const testSetupToken = "setup-token-for-tests"

func TestRegisterFirstNeedsSetupToken(t *testing.T) {
	svc := newTestService(t)
	for _, token := range []string{"", "wrong", testSetupToken + " ", strings.ToUpper(testSetupToken)} {
		// The password is weak too, but nothing looks at it, let alone hashes it.
		if u, err := svc.Register(t.Context(), "mallory", "mallory@example.com", "weak", token); u != nil || !errors.Is(err, ErrSetupToken) {
			t.Errorf("Register with %q = %v, %v; want ErrSetupToken", token, u, err)
		}
	}
	// The transaction checks again, as the users may have changed since.
	err := svc.serializable(t.Context(), func(tx db.Querier) error {
		_, err := svc.createUser(t.Context(), tx, "mallory", "mallory@example.com", "hash", "wrong")
		return err
	})
	if !errors.Is(err, ErrSetupToken) {
		t.Errorf("createUser = %v, want ErrSetupToken", err)
	}
	if has, err := svc.HasUsers(t.Context()); has || err != nil {
		t.Fatalf("users = %v, %v; want none", has, err)
	}
	if u, err := svc.Register(t.Context(), "owner", "owner@example.com", testPassword, testSetupToken); err != nil || u.Role != RoleSudo {
		t.Errorf("Register = %v, %v; want a sudo", u, err)
	}
	if u, err := svc.Register(t.Context(), "reader", "reader@example.com", testPassword, "wrong"); err != nil || u.Role != RoleUser {
		t.Errorf("second user = %v, %v; want the token ignored", u, err)
	}
}

// loggedSetupToken starts the setup without a token of the operator, and returns the
// one it logs, or "".
func loggedSetupToken(t *testing.T, svc *Service) string {
	t.Helper()
	var logs bytes.Buffer
	if err := svc.InitSetupToken(t.Context(), "", slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`setup_token=(\w+)`).FindStringSubmatch(logs.String()); m != nil {
		return m[1]
	}
	return ""
}

func TestInitSetupTokenMakesOne(t *testing.T) {
	svc := newTestService(t)
	first, second := loggedSetupToken(t, svc), loggedSetupToken(t, svc) // as after a restart
	if len(second) < 26 || first == second {
		t.Fatalf("tokens = %q and %q, want two random ones", first, second)
	}
	if _, err := svc.Register(t.Context(), "owner", "owner@example.com", testPassword, first); !errors.Is(err, ErrSetupToken) {
		t.Errorf("Register with the token before the restart = %v, want ErrSetupToken", err)
	}
	if _, err := svc.Register(t.Context(), "owner", "owner@example.com", testPassword, second); err != nil {
		t.Errorf("Register with the logged token = %v", err)
	}
	if token := loggedSetupToken(t, svc); token != "" {
		t.Errorf("logged %q although there is a user", token)
	}
}

// A service that was never given a token lets nobody in, not even without one.
func TestRegisterWithoutInitSetupToken(t *testing.T) {
	svc := newTestService(t)
	svc = NewService(svc.conn, svc.dialect, newFakeOptions())
	if _, err := svc.Register(t.Context(), "owner", "owner@example.com", testPassword, ""); !errors.Is(err, ErrSetupToken) {
		t.Errorf("Register = %v, want ErrSetupToken", err)
	}
}

func TestInitSetupTokenDatabaseError(t *testing.T) {
	svc := newTestService(t)
	if err := svc.conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := svc.InitSetupToken(context.Background(), "", slog.New(slog.DiscardHandler)); err == nil {
		t.Error("no error without a database")
	}
}
