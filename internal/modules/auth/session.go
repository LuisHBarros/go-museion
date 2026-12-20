package auth

import (
	"errors"
	"time"
)

const tokenLifetime = 3 * time.Hour

// Session is one login of a user. TokenHash is the hex SHA-256 of the token the
// client holds; the token itself is never stored. The session stops being valid
// at ExpiresAt.
type Session struct {
	TokenHash string
	UserID    int64
	ExpiresAt time.Time
}

// Errors returned by NewSession: ErrEmptyUserIDOnSession when the user id is zero
// or negative, ErrEmptyTokenHashOnSession when the token hash is empty.
var (
	ErrEmptyUserIDOnSession    = errors.New("session: UserID is required")
	ErrEmptyTokenHashOnSession = errors.New("session: TokenHash is required")
)

// NewSession returns a session that expires 3 hours from now, in UTC. It does not
// store it. tokenHash is the hash of the token, never the raw token.
func NewSession(userID int64, tokenHash string) (*Session, error) {
	if userID <= 0 {
		return nil, ErrEmptyUserIDOnSession
	}
	if tokenHash == "" {
		return nil, ErrEmptyTokenHashOnSession
	}
	now := time.Now().UTC()
	return &Session{
		TokenHash: tokenHash,
		UserID:    userID,
		ExpiresAt: now.Add(tokenLifetime),
	}, nil
}
