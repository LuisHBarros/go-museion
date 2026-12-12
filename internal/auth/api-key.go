package auth

import (
	"errors"
	"time"
)

type APIKey struct {
	ID         int64
	UserID     int64
	Name       string
	KeyHash    string
	LastUsedAt time.Time
}

var (
	ErrEmptyUserIDOnAPIKey  = errors.New("APIKey: UserID is required")
	ErrEmptyNameOnAPIKey    = errors.New("APIKey: name is required")
	ErrEmptyKeyHashOnAPIKey = errors.New("APIKey: KeyHash is required")
)

func CreateAPIKey(userID int64, name string, keyHash string) (*APIKey, error) {
	if userID <= 0 {
		return nil, ErrEmptyUserIDOnAPIKey
	}
	if name == "" {
		return nil, ErrEmptyNameOnAPIKey
	}
	if keyHash == "" {
		return nil, ErrEmptyKeyHashOnAPIKey
	}
	now := time.Now().UTC()
	return &APIKey{
		UserID:     userID,
		Name:       name,
		KeyHash:    keyHash,
		LastUsedAt: now,
	}, nil
}
