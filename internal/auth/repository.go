package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"go-museion/internal/db"
)

var (
	ErrUserNotFound    = errors.New("user: not found")
	ErrUserExists      = errors.New("user: username or email already taken")
	ErrSessionNotFound = errors.New("session: not found or expired")
)

type Repository struct {
	db db.Transaction
	d  db.Dialect
}

func NewRepository(conn db.Transaction, d db.Dialect) *Repository {
	return &Repository{db: conn, d: d}
}

// ---- users ----

const usersColumns = "id, username, email, password_hash, role, created_at"

func (r *Repository) CreateUser(ctx context.Context, u *User) error {
	id, err := r.d.InsertID(ctx, r.db,
		`
		INSERT INTO users (username, email, password_hash, role, created_at)
		VALUES (?, ?, ?, ?, ?)
`, u.Username, u.Email, u.PasswordHash, u.Role, u.CreatedAt)

	if err != nil {
		if db.IsUniqueViolation(err) {
			return ErrUserExists
		}
		return fmt.Errorf("create user: %w", err)
	}
	u.ID = id
	return nil
}

// HasUsers reports whether at least one user exists.
func (r *Repository) HasUsers(ctx context.Context) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check users: %w", err)
	}
	return exists, nil
}

func (r *Repository) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	err := r.db.QueryRowContext(ctx,
		`SELECT * FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query user by username %w", err)
	}
	return &u, nil
}

func (r *Repository) CreateSession(ctx context.Context, s *Session) error {
	q := r.d.Rebind(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`)
	_, err := r.db.ExecContext(ctx, q, s.TokenHash, s.UserID, s.ExpiresAt)
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

func (r *Repository) DeleteSession(ctx context.Context, token string) error {
	q := r.d.Rebind(`DELETE FROM sessions WHERE token = ?`)
	_, err := r.db.ExecContext(ctx, q, token)
	return err
}
