package auth

import (
	"errors"
	"time"
)

const tokenLifetimeSec = 60 * 60 * 3 // 3 hours

type Session struct {
	TokenHash string
	UserID    int64
	ExpiresAt time.Time
}

var (
	ErrEmptyUserIDOnSession    = errors.New("session: UserID is required")
	ErrEmptyTokenHashOnSession = errors.New("session: TokenHash is required")
)

func CreateSession(userId int64, tokenHash string) (*Session, error) {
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
