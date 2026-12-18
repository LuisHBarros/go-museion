package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"go-museion/internal/db"
	"net/mail"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Service struct {
	conn    *sql.DB
	dialect db.Dialect
}

func NewService(conn *sql.DB, dialect db.Dialect) *Service {
	return &Service{conn: conn, dialect: dialect}
}

var (
	ErrInvalidCredentials  = errors.New("user services: Invalid Credentials")
	ErrInvalidEmail        = errors.New("user services: Invalid Email")
	ErrUsernameHasAccent   = errors.New("user services: Username Has Accent")
	ErrUsernameSpecialChar = errors.New("user services: Invalid Username")
)

// dummyHash is computed once, on first use, with the same argon2 parameters
// as real hashes.
var dummyHash = sync.OnceValue(func() string {
	h, err := hashPassword("museion-dummy-password")
	if err != nil {
		panic(fmt.Sprintf("auth: dummy hash: %v", err))
	}
	return h
})

func (s *Service) Register(ctx context.Context, username, email, password string) (*User, error) {
	if err := normalizeUsername(&username); err != nil {
		return nil, err
	}
	if err := normalizeEmail(&email); err != nil {
		return nil, err
	}
	if err := verifyPasswordStrength(password); err != nil {
		return nil, err
	}
	hash, err := hashPassword(password) // argon2id
	if err != nil {
		return nil, err
	}
	// Serializable, so two registrations on an empty database cannot both
	// see HasUsers == false and both become sudo: the database aborts one of
	// them, and the retry then sees the first user and gets RoleUser.
	opts := &sql.TxOptions{Isolation: sql.LevelSerializable}
	var user *User
	for attempt := 1; ; attempt++ {
		err = db.WithTransaction(ctx, s.conn, opts, func(tx db.Querier) (err error) {
			user, err = s.createUser(ctx, tx, username, email, hash)
			return err
		})
		if err == nil {
			return user, nil
		}
		if attempt == maxRegisterAttempts || !db.IsSerializationFailure(err) {
			return nil, err
		}
	}
}

const maxRegisterAttempts = 3

// createUser is Register's transaction body.
func (s *Service) createUser(ctx context.Context, tx db.Querier, username, email, hash string) (*User, error) {
	repo := NewRepository(tx, s.dialect)
	// Friendly early check. Concurrent registrations can still race past
	// it; the UNIQUE constraints (mapped to ErrUserExists in CreateUser)
	// are what actually guarantee uniqueness.
	exists, err := repo.UserExists(ctx, username, email)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, ErrUserExists
	}
	hasUsers, err := repo.HasUsers(ctx)
	if err != nil {
		return nil, err
	}
	role := RoleUser
	if !hasUsers {
		role = RoleSudo
	}
	user, err := NewUser(username, email, hash, role)
	if err != nil {
		return nil, err
	}
	if err := repo.CreateUser(ctx, user); err != nil {
		return nil, err
	}
	return user, nil
}

// Login checks the credentials and opens a session. It returns the raw
// session token, which the caller hands to the client once: only its hash
// is stored, so it cannot be recovered later. The client sends it back to
// authenticate and to Logout.
func (s *Service) Login(ctx context.Context, username, password string) (token string, session *Session, err error) {
	if err := normalizeUsername(&username); err != nil {
		return "", nil, ErrInvalidCredentials
	}
	if username == "" || password == "" {
		return "", nil, ErrInvalidCredentials
	}
	repo := NewRepository(s.conn, s.dialect)
	user, err := repo.GetUserByUsername(ctx, username)
	// Unknown users are verified against a dummy hash so they cost the same
	// argon2 work as known ones: no username enumeration via timing or errors.
	hash := dummyHash()
	switch {
	case err == nil:
		hash = user.PasswordHash
	case !errors.Is(err, ErrUserNotFound):
		return "", nil, fmt.Errorf("get user: %w", err)
	}
	ok, verifyErr := verifyPassword(password, hash)
	if verifyErr != nil {
		return "", nil, fmt.Errorf("verify password: %w", verifyErr)
	}
	if user == nil || !ok {
		return "", nil, ErrInvalidCredentials
	}

	token = rand.Text() // 130-bit random, opaque; only its hash is stored
	session, err = NewSession(user.ID, hashToken(token))
	if err != nil {
		return "", nil, fmt.Errorf("new session: %w", err)
	}
	if err := repo.CreateSession(ctx, session); err != nil {
		return "", nil, fmt.Errorf("create session: %w", err)
	}
	return token, session, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	repo := NewRepository(s.conn, s.dialect)
	err := repo.DeleteSession(ctx, hashToken(token))
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// Authenticate resolves a raw session token to its user. It returns
// ErrSessionNotFound when the token is unknown or expired; an expired session
// is deleted on the way out. Expiry is checked here, in Go, rather than in SQL,
// so it behaves the same on every dialect (SQLite stores times as text).
func (s *Service) Authenticate(ctx context.Context, token string) (*User, error) {
	if token == "" {
		return nil, ErrSessionNotFound
	}
	repo := NewRepository(s.conn, s.dialect)
	tokenHash := hashToken(token)
	session, err := repo.GetSession(ctx, tokenHash)
	if err != nil {
		return nil, err // ErrSessionNotFound or a wrapped DB error
	}
	if !time.Now().Before(session.ExpiresAt) {
		// Best effort: a failed delete still leaves the session unusable.
		_ = repo.DeleteSession(ctx, tokenHash)
		return nil, ErrSessionNotFound
	}
	user, err := repo.GetUserByID(ctx, session.UserID)
	if errors.Is(err, ErrUserNotFound) {
		// Cascade should prevent this; treat it as a dead session.
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get session user: %w", err)
	}
	return user, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func normalizeUsername(u *string) error {
	*u = strings.ToLower(strings.TrimSpace(*u))
	for _, r := range *u {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '.', r == '-':
			continue // allowed
		case unicode.Is(unicode.Mn, r), r > unicode.MaxASCII && unicode.IsLetter(r):
			return ErrUsernameHasAccent
		default:
			return ErrUsernameSpecialChar
		}
	}
	return nil
}

func normalizeEmail(e *string) error {
	*e = strings.ToLower(strings.TrimSpace(*e))
	addr, err := mail.ParseAddress(strings.TrimSpace(*e))
	if err != nil || addr.Address != *e {
		return ErrInvalidEmail
	}
	return nil
}
