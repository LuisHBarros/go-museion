package auth

import (
	"context"
	"errors"
	"testing"
)

func TestChangePasswordEndsOtherSessions(t *testing.T) {
	const oldPassword, newPassword = "old-password-1!", "new-password-2!"
	ctx := context.Background()
	svc := newTestService(t)

	login := func(username string) string {
		t.Helper()
		token, _, err := svc.Login(ctx, username, oldPassword, testIP)
		if err != nil {
			t.Fatalf("login %s: %v", username, err)
		}
		return token
	}
	for _, name := range []string{"alice", "bobby"} {
		if _, err := svc.Register(ctx, name, name+"@example.com", oldPassword, testSetupToken); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	current, other, bobby := login("alice"), login("alice"), login("bobby")

	user, err := svc.Authenticate(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	userCtx := context.WithValue(ctx, ctxKey{}, user)

	// A wrong current password changes nothing.
	err = svc.ChangePassword(userCtx, current, "wrong-password-1!", newPassword)
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong current password: got %v, want ErrInvalidCredentials", err)
	}
	if _, err := svc.Authenticate(ctx, other); err != nil {
		t.Fatalf("other session ended by a failed change: %v", err)
	}

	if err := svc.ChangePassword(userCtx, current, oldPassword, newPassword); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if _, err := svc.Authenticate(ctx, current); err != nil {
		t.Errorf("current session was ended: %v", err)
	}
	if _, err := svc.Authenticate(ctx, other); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("other session: got %v, want ErrSessionNotFound", err)
	}
	if _, err := svc.Authenticate(ctx, bobby); err != nil {
		t.Errorf("another user's session was ended: %v", err)
	}
	if _, _, err := svc.Login(ctx, "alice", oldPassword, testIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("login with old password: got %v, want ErrInvalidCredentials", err)
	}
	if _, _, err := svc.Login(ctx, "alice", newPassword, testIP); err != nil {
		t.Errorf("login with new password: %v", err)
	}
}
