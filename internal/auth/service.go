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
	"strings"
)

type Service struct {
	conn    *sql.DB
	dialect db.Dialect
}

var (
	ErrInvalidCredentials = errors.New("user services: Invalid Credentials")
)

func (s *Service) Register(ctx context.Context, username string, email string, password string) (*User, error) {
	hash, err := hashPassword(password) // argon2id
	if err != nil {
		return nil, err
	}
	var user *User
	err = db.WithTransaction(ctx, s.conn, func(tx *sql.Tx) error {
		repo := NewRepository(tx, s.dialect)
		hasUsers, err := repo.HasUsers(ctx)
		if err != nil {
			return err
		}
		role := RoleUser
		if !hasUsers {
			role = RoleSudo
		}
		if user, err = NewUser(username, email, hash, role); err != nil {
			return err
		}
		return repo.CreateUser(ctx, user)
	})
	return user, err
}

func (s *Service) Login(ctx context.Context, username string, password string) (*Session, error) {
	username = normalizeUsername(username)
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	repo := NewRepository(s.conn, s.dialect)
	user, err := repo.GetUserByUsername(ctx, username)
	var hash string
	switch {
	case err == nil:
		hash = user.PasswordHash
	case !errors.Is(err, ErrUserNotFound):
		return nil, fmt.Errorf("get user: %w", err)
	}
	ok, verifyErr := verifyPassword(password, hash)
	if verifyErr != nil {
		return nil, fmt.Errorf("verify password: %w", verifyErr)
	}
	if err != nil || !ok {
		return nil, ErrInvalidCredentials
	}

	token := rand.Text() // sub for jwt?
	session, err := NewSession(user.ID, hashToken(token))
	if err != nil {
		return nil, fmt.Errorf("new session: %w", err)
	}
	if err := repo.CreateSession(ctx, session); err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	return session, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	repo := NewRepository(s.conn, s.dialect)
	err := repo.DeleteSession(ctx, hashToken(token))
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func normalizeUsername(u string) string {
	return strings.ToLower(strings.TrimSpace(u))
}
