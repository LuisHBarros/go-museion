package auth

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestNewSession(t *testing.T) {
	// synctest freezes the clock, so the expiry can be checked exactly.
	synctest.Test(t, func(t *testing.T) {
		s, err := NewSession(42, "token-hash", testSessionTTL)
		if err != nil {
			t.Fatalf("NewSession: %v", err)
		}
		if s.UserID != 42 || s.TokenHash != "token-hash" {
			t.Errorf("session = %+v, want user 42 and hash %q", *s, "token-hash")
		}
		if want := time.Now().Add(testSessionTTL); !s.ExpiresAt.Equal(want) {
			t.Errorf("ExpiresAt = %v, want %v", s.ExpiresAt, want)
		}
		// SQLite compares times as text, so they must be stored in UTC.
		if s.ExpiresAt.Location() != time.UTC {
			t.Errorf("ExpiresAt is in %v, want UTC", s.ExpiresAt.Location())
		}
	})
}

func TestNewSessionInvalid(t *testing.T) {
	tests := []struct {
		name      string
		userID    int64
		tokenHash string
		ttl       time.Duration
		want      error
	}{
		{"zero user ID", 0, "token-hash", testSessionTTL, ErrEmptyUserIDOnSession},
		{"negative user ID", -1, "token-hash", testSessionTTL, ErrEmptyUserIDOnSession},
		{"empty token hash", 1, "", testSessionTTL, ErrEmptyTokenHashOnSession},
		{"zero lifetime", 1, "token-hash", 0, ErrInvalidSessionTTL},
		{"negative lifetime", 1, "token-hash", -time.Hour, ErrInvalidSessionTTL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := NewSession(tt.userID, tt.tokenHash, tt.ttl)
			if s != nil || !errors.Is(err, tt.want) {
				t.Errorf("NewSession(%d, %q) = %v, %v; want nil, %v", tt.userID, tt.tokenHash, s, err, tt.want)
			}
		})
	}
}
