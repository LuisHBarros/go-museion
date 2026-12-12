package auth

import (
	"errors"
	"strings"
	"time"
)

type User struct {
	ID           int64
	Username     string
	Email        string
	PasswordHash string
	Role         Role
	CreatedAt    time.Time
}

var (
	ErrEmptyUsernameOnUser     = errors.New("user: username is empty")
	ErrEmptyEmailOnUser        = errors.New("user: email is empty")
	ErrEmptyPasswordHashOnUser = errors.New("user: password hash is empty")
	ErrEmptyRoleOnUser         = errors.New("user: role is empty")
)

func CreateUser(username, email, passwordHash string, role Role) (*User, error) {
	username = strings.TrimSpace(username)
	email = strings.TrimSpace(email)

	if username == "" {
		return nil, ErrEmptyUsernameOnUser
	}
	if email == "" {
		return nil, ErrEmptyEmailOnUser
	}
	if passwordHash == "" {
		return nil, ErrEmptyPasswordHashOnUser
	}
	if role == "" {
		return nil, ErrEmptyRoleOnUser
	}
	if !role.Valid() {
		return nil, ErrInvalidRole
	}

	return &User{
		Username:     username,
		Email:        email,
		PasswordHash: passwordHash,
		Role:         role,
		CreatedAt:    time.Now().UTC(),
	}, nil
}
