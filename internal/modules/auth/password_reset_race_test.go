package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"go-museion/internal/platform/limit"
)

// A request that read the old password hash, and waits for a slot while sudo resets the
// password, must fail. A new method that checks a password and then writes needs a case.
func TestOldPasswordIsUselessAfterAReset(t *testing.T) {
	const newPassword = "new-password-2!"
	tests := []struct {
		name string
		use  func(ctx context.Context, svc *Service, u *User) error
	}{
		{"Login", func(ctx context.Context, svc *Service, u *User) error {
			_, _, err := svc.Login(ctx, u.Username, testPassword, testIP)
			return err
		}},
		{"ChangePassword", func(ctx context.Context, svc *Service, u *User) error {
			return svc.ChangePassword(context.WithValue(ctx, ctxKey{}, u), "token", testPassword, "thief-password-3!")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { useDuringReset(t, newPassword, tt.use) })
	}
}

// useDuringReset runs use, which has the password of before, while a reset to
// newPassword is under way.
func useDuringReset(t *testing.T, newPassword string, use func(context.Context, *Service, *User) error) {
	t.Helper()
	svc := newTestService(t)
	registerTestUser(t, svc, "robert")
	u, err := NewRepository(svc.conn, svc.dialect).GetUserByUsername(t.Context(), "robert")
	if err != nil {
		t.Fatal(err)
	}
	svc.hashes = limit.New(2, hashWait)
	first, err := svc.hashes.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.hashes.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer second()

	reset, old := make(chan error, 1), make(chan error, 1)
	go func() { reset <- svc.ResetPassword(t.Context(), Actor{}, u.ID, newPassword) }() // first in line
	time.Sleep(200 * time.Millisecond)
	go func() { old <- use(t.Context(), svc, u) }()
	time.Sleep(200 * time.Millisecond)
	first()

	if err := <-reset; err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if err := <-old; !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("with the old password: %v, want ErrInvalidCredentials", err)
	}
	if _, _, err := svc.Login(t.Context(), "robert", newPassword, testIP); err != nil {
		t.Errorf("login with the new password: %v", err)
	}
}
