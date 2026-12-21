package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"go-museion/internal/platform/db"
)

// Errors callers can check for with errors.Is:
//   - ErrUserNotFound: no user has the requested id or username.
//   - ErrUserExists: another user already has the username or the email.
//   - ErrSessionNotFound: the session does not exist. Service also returns it
//     for an expired session, so clients cannot tell the two apart.
var (
	ErrUserNotFound    = errors.New("user: not found")
	ErrUserExists      = errors.New("user: username or email already taken")
	ErrSessionNotFound = errors.New("session: not found or expired")
)

// Repository reads and writes users and sessions. It does not validate or
// normalize what it is given; that is up to Service and NewUser.
type Repository struct {
	db db.Querier
	d  db.Dialect
}

// NewRepository returns a Repository that runs its queries on conn, which is
// either the connection pool or a transaction from db.WithTransaction.
func NewRepository(conn db.Querier, d db.Dialect) *Repository {
	return &Repository{db: conn, d: d}
}

// ---- users ----

const usersColumns = "id, username, email, password_hash, role, created_at"

// CreateUser inserts u and sets u.ID to the generated id. It returns
// ErrUserExists when the username or email is already taken.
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

// UserExists reports whether a user already has this username or email.
// Both are expected to be normalized (trimmed, lowercased) by the caller.
func (r *Repository) UserExists(ctx context.Context, username, email string) (bool, error) {
	var exists bool
	q := r.d.Rebind(`SELECT EXISTS (SELECT 1 FROM users WHERE username = ? OR email = ?)`)
	if err := r.db.QueryRowContext(ctx, q, username, email).Scan(&exists); err != nil {
		return false, fmt.Errorf("check user exists: %w", err)
	}
	return exists, nil
}

// GetUserByUsername returns the user with this username, or ErrUserNotFound.
// The username is expected to be normalized (trimmed, lowercased) by the caller.
func (r *Repository) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	q := r.d.Rebind(`SELECT ` + usersColumns + ` FROM users WHERE username = ? AND disabled = FALSE`)
	err := r.db.QueryRowContext(ctx, q, username).
		Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query user by username: %w", err)
	}
	return &u, nil
}

// GetUserByID returns the user with this id, or ErrUserNotFound.
func (r *Repository) GetUserByID(ctx context.Context, id int64) (*User, error) {
	var u User
	q := r.d.Rebind(`SELECT ` + usersColumns + ` FROM users WHERE id = ? AND disabled = FALSE`)
	err := r.db.QueryRowContext(ctx, q, id).
		Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query user by id: %w", err)
	}
	return &u, nil
}

// ---- sessions ----

// GetSession returns the session with this token hash, expired or not:
// the caller decides what an expired session means.
func (r *Repository) GetSession(ctx context.Context, tokenHash string) (*Session, error) {
	var s Session
	q := r.d.Rebind(`SELECT token_hash, user_id, expires_at FROM sessions WHERE token_hash = ?`)
	err := r.db.QueryRowContext(ctx, q, tokenHash).Scan(&s.TokenHash, &s.UserID, &s.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query session: %w", err)
	}
	return &s, nil
}

// CreateSession inserts s. s.ExpiresAt must be UTC, as NewSession sets it, or
// DeleteExpiredSessions compares it wrongly on SQLite.
func (r *Repository) CreateSession(ctx context.Context, s *Session) error {
	q := r.d.Rebind(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`)
	_, err := r.db.ExecContext(ctx, q, s.TokenHash, s.UserID, s.ExpiresAt)
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

// DeleteExpiredSessions removes every session that expired at or before now,
// and returns how many it removed. now must be UTC: SQLite stores times as
// text, and the comparison is only correct when both sides use the same zone.
func (r *Repository) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	q := r.d.Rebind(`DELETE FROM sessions WHERE expires_at <= ?`)
	res, err := r.db.ExecContext(ctx, q, now.UTC())
	if err != nil {
		return 0, fmt.Errorf("delete expired sessions: %w", err)
	}
	return res.RowsAffected()
}

// UpdatePasswordHash replaces the user's password hash.
func (r *Repository) UpdatePasswordHash(ctx context.Context, userID int64, newPassword string) error {
	q := r.d.Rebind(`UPDATE users SET password_hash = ? WHERE id = ?`)
	_, err := r.db.ExecContext(ctx, q, newPassword, userID)
	if err != nil {
		return fmt.Errorf("update password hash: %w", err)
	}
	return nil
}

// DeleteSession removes session of the user.
// revokesTokenHash
func (r *Repository) DeleteSession(ctx context.Context, tokenHash string) error {
	q := r.d.Rebind(`DELETE FROM sessions WHERE token_hash = ?`)
	_, err := r.db.ExecContext(ctx, q, tokenHash)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// DeleteOtherSessions removes every session of the user except the one with
// keepTokenHash.
func (r *Repository) DeleteOtherSessions(ctx context.Context, userID int64, keepTokenHash string) error {
	q := r.d.Rebind(`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`)
	_, err := r.db.ExecContext(ctx, q, userID, keepTokenHash)
	if err != nil {
		return fmt.Errorf("delete other sessions: %w", err)
	}
	return nil
}
