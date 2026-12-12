package auth

import (
	"errors"
	"time"
)

const tokenLifetimeSec = 3 * time.Hour

type Session struct {
	TokenHash string
	UserID    int64
	ExpiresAt time.Time
}

var (
	ErrEmptyUserIDOnSession    = errors.New("session: UserID is required")
	ErrEmptyTokenHashOnSession = errors.New("session: TokenHash is required")
)

func NewSession(userId int64, tokenHash string) (*Session, error) {
	if userId <= 0 {
		return nil, ErrEmptyUserIDOnSession
	}
	if tokenHash == "" {
		return nil, ErrEmptyTokenHashOnSession
	}
	now := time.Now().UTC()
	return &Session{
		TokenHash: tokenHash,
		UserID:    userId,
		ExpiresAt: now.Add(tokenLifetimeSec),
	}, nil
}
