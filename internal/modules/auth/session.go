package auth

import (
	"errors"
	"time"

	"go-museion/internal/platform/db"
)

// Session is one login of a user. TokenHash is the hex SHA-256 of the token the
// client holds; the token itself is never stored. The session stops being valid
// at ExpiresAt.
type Session struct {
	TokenHash    string
	UserID       int64
	ExpiresAt    time.Time
	DeadlineUnix int64
	TTLSeconds   int64
}

// Errors returned by NewSession: ErrEmptyUserIDOnSession when the user id is zero
// or negative, ErrEmptyTokenHashOnSession when the token hash is empty,
// ErrInvalidSessionTTL when the lifetime is zero or negative.
var (
	ErrEmptyUserIDOnSession    = errors.New("session: UserID is required")
	ErrEmptyTokenHashOnSession = errors.New("session: TokenHash is required")
	ErrInvalidSessionTTL       = errors.New("session: lifetime must be positive")
)

// NewSession returns a session that expires ttl from now, in UTC. It does not
// store it. tokenHash is the hash of the token, never the raw token.
func NewSession(userID int64, tokenHash string, ttl time.Duration) (*Session, error) {
	if userID <= 0 {
		return nil, ErrEmptyUserIDOnSession
	}
	if tokenHash == "" {
		return nil, ErrEmptyTokenHashOnSession
	}
	if ttl <= 0 {
		return nil, ErrInvalidSessionTTL
	}
	now := db.Now()
	return &Session{
		TokenHash:    tokenHash,
		UserID:       userID,
		ExpiresAt:    now.Add(ttl),
		DeadlineUnix: now.Add(30 * 24 * time.Hour).Unix(), TTLSeconds: int64(ttl / time.Second),
	}, nil
}
