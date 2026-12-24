package auth

import (
	"context"
	"testing"
)

// countedSlots counts the hash slots that are taken.
type countedSlots struct{ taken int }

func (c *countedSlots) Acquire(context.Context) (func(), error) {
	c.taken++
	return func() {}, nil
}

// One wait for a slot ends before the server's write timeout; two need not.
func TestChangePasswordTakesOneSlot(t *testing.T) {
	svc := newTestService(t)
	registerTestUser(t, svc, "reader")
	user, err := NewRepository(svc.conn, svc.dialect).GetUserByUsername(t.Context(), "reader")
	if err != nil {
		t.Fatal(err)
	}
	slots := &countedSlots{}
	svc.hashes = slots
	ctx := context.WithValue(t.Context(), ctxKey{}, user)
	if err := svc.ChangePassword(ctx, "token", testPassword, "new-password-2!"); err != nil {
		t.Fatal(err)
	}
	if slots.taken != 1 {
		t.Errorf("slots taken = %d, want 1", slots.taken)
	}
}
