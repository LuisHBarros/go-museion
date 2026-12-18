package auth

import (
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode"
)

type User struct {
	ID           int64
	Username     string
	Email        string
	PasswordHash string
	Role         Role
	CreatedAt    time.Time
}

const (
	maxEmailLength    = 254
	minEmailLength    = 10
	maxUsernameLength = 64 // VARCHAR(64) in the MySQL schema
	minUsernameLength = 4
)

var (
	ErrEmptyUsernameOnUser     = errors.New("user: username is empty")
	ErrEmptyEmailOnUser        = errors.New("user: email is empty")
	ErrEmptyPasswordHashOnUser = errors.New("user: password hash is empty")
	ErrEmptyRoleOnUser         = errors.New("user: role is empty")

	ErrMaxUsernameLength = errors.New("user: username is too long")
	ErrMinUsernameLength = errors.New("user: username is too short")
	ErrMaxEmailLength    = errors.New("user: email is too long")
	ErrMinEmailLength    = errors.New("user: email is too short")

	ErrInvalidEmail        = errors.New("user: invalid email")
	ErrUsernameHasAccent   = errors.New("user: username has accent")
	ErrUsernameSpecialChar = errors.New("user: invalid username")
)

func NewUser(username, email, passwordHash string, role Role) (*User, error) {
	username, err := validateUsername(username)
	if err != nil {
		return nil, err
	}
	email, err = validateEmail(email)
	if err != nil {
		return nil, err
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

func validateUsername(u string) (string, error) {
	u = strings.ToLower(strings.TrimSpace(u))
	if u == "" {
		return "", ErrEmptyUsernameOnUser
	}

	// all allowed chars are ASCII, so len == rune count
	if len(u) < minUsernameLength {
		return "", ErrMinUsernameLength
	}
	if len(u) > maxUsernameLength {
		return "", ErrMaxUsernameLength
	}

	for _, r := range u {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			// allowed
		case unicode.Is(unicode.Mn, r), r > unicode.MaxASCII && unicode.IsLetter(r):
			return "", ErrUsernameHasAccent
		default:
			return "", ErrUsernameSpecialChar
		}
	}
	return u, nil
}

func validateEmail(e string) (string, error) {
	e = strings.ToLower(strings.TrimSpace(e))
	if e == "" {
		return "", ErrEmptyEmailOnUser
	}
	if len(e) < minEmailLength {
		return "", ErrMinEmailLength
	}
	if len(e) > maxEmailLength { // RFC 5321: 254 bytes
		return "", ErrMaxEmailLength
	}

	addr, err := mail.ParseAddress(e)
	if err != nil || addr.Address != e {
		return "", ErrInvalidEmail
	}
	return e, nil
}
