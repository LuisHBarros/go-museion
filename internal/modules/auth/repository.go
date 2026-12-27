package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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

const usersColumns = "id, username, email, password_hash, role, created_at, disabled_at, last_login_at"

func (u *User) dests() []any {
	return []any{
		&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt,
		&u.DisabledAt, &u.LastLoginAt,
	}
}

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

// GetUserByUsername returns the user with this username, disabled or not, or
// ErrUserNotFound.
// The username is expected to be normalized (trimmed, lowercased) by the caller.
func (r *Repository) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	q := r.d.Rebind(`SELECT ` + usersColumns + ` FROM users WHERE username = ?`)
	err := r.db.QueryRowContext(ctx, q, username).
		Scan(u.dests()...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query user by username: %w", err)
	}
	return &u, nil
}

// GetUserByID returns the user with this id, disabled or not, or ErrUserNotFound.
// Whoever lets a request in with it must check User.Disabled.
func (r *Repository) GetUserByID(ctx context.Context, id int64) (*User, error) {
	var u User
	q := r.d.Rebind(`SELECT ` + usersColumns + ` FROM users WHERE id = ?`)
	err := r.db.QueryRowContext(ctx, q, id).
		Scan(u.dests()...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query user by id: %w", err)
	}
	return &u, nil
}

// SetLastLogin records when the user last logged in, if passwordHash, the one that was
// checked, is still theirs; else it returns ErrInvalidCredentials. It locks the row, so
// a password reset waits for the end of the transaction.
func (r *Repository) SetLastLogin(ctx context.Context, userID int64, passwordHash string, now time.Time) error {
	res, err := r.d.Exec(ctx, r.db, `UPDATE users SET last_login_at = ? WHERE id = ? AND password_hash = ?`,
		now, userID, passwordHash)
	if err != nil {
		return fmt.Errorf("set last login: %w", err)
	}
	if err := stillTheirs(res); !errors.Is(err, ErrInvalidCredentials) {
		return err
	}
	// MySQL counts the rows that changed, not those that matched: this one may have had
	// this time already.
	var matched int
	if err := r.d.QueryRow(ctx, r.db, `SELECT COUNT(*) FROM users WHERE id = ? AND password_hash = ?`,
		userID, passwordHash).Scan(&matched); err != nil {
		return fmt.Errorf("set last login: %w", err)
	}
	if matched == 0 {
		return ErrInvalidCredentials
	}
	return nil
}

// ReplacePasswordHash is UpdatePasswordHash for a user who gave the password of
// oldHash. If that is no longer theirs, it returns ErrInvalidCredentials.
func (r *Repository) ReplacePasswordHash(ctx context.Context, userID int64, oldHash, newHash string) error {
	res, err := r.d.Exec(ctx, r.db, `UPDATE users SET password_hash = ? WHERE id = ? AND password_hash = ?`,
		newHash, userID, oldHash)
	if err != nil {
		return fmt.Errorf("replace password hash: %w", err)
	}
	return stillTheirs(res)
}

// stillTheirs returns ErrInvalidCredentials if the password hash in the WHERE of an
// UPDATE matched no user.
func stillTheirs(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated users: %w", err)
	}
	if n == 0 {
		return ErrInvalidCredentials
	}
	return nil
}

// SetRole changes the user's role.
func (r *Repository) SetRole(ctx context.Context, userID int64, role Role) error {
	if _, err := r.d.Exec(ctx, r.db, `UPDATE users SET role = ? WHERE id = ?`, role, userID); err != nil {
		return fmt.Errorf("set role: %w", err)
	}
	return nil
}

// SetDisabledAt disables the user, or enables them again if at is nil.
func (r *Repository) SetDisabledAt(ctx context.Context, userID int64, at *time.Time) error {
	if _, err := r.d.Exec(ctx, r.db, `UPDATE users SET disabled_at = ? WHERE id = ?`, at, userID); err != nil {
		return fmt.Errorf("set disabled: %w", err)
	}
	return nil
}

// DeleteUser removes the user and, by cascade, everything that belongs to them.
func (r *Repository) DeleteUser(ctx context.Context, userID int64) error {
	if _, err := r.d.Exec(ctx, r.db, `DELETE FROM users WHERE id = ?`, userID); err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	return nil
}

// HasOtherActiveSudo reports whether a sudo other than this user can log in.
func (r *Repository) HasOtherActiveSudo(ctx context.Context, userID int64) (bool, error) {
	var exists bool
	err := r.d.QueryRow(ctx, r.db,
		`SELECT EXISTS (SELECT 1 FROM users WHERE role = ? AND disabled_at IS NULL AND id <> ?)`, RoleSudo, userID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check other sudo: %w", err)
	}
	return exists, nil
}

// matchesUser needs the pattern of likePattern twice. The escape character is not
// a backslash, which MySQL and Postgres read differently.
const matchesUser = ` FROM users WHERE (username LIKE ? ESCAPE '!' OR email LIKE ? ESCAPE '!')`

// likePattern returns the LIKE pattern for the texts that contain q, whose own
// wildcards are escaped.
func likePattern(q string) string {
	return "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(q) + "%"
}

// CountUsers returns how many users have q in their username or email. An empty q
// matches everyone. q is expected to be normalized by the caller.
func (r *Repository) CountUsers(ctx context.Context, q string) (int64, error) {
	var n int64
	pattern := likePattern(q)
	if err := r.d.QueryRow(ctx, r.db, `SELECT COUNT(*)`+matchesUser, pattern, pattern).Scan(&n); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return n, nil
}

// ListUsers returns one page of the users CountUsers counts, by username.
func (r *Repository) ListUsers(ctx context.Context, q string, limit, offset int) ([]*User, error) {
	pattern := likePattern(q)
	rows, err := r.db.QueryContext(ctx,
		r.d.Rebind(`SELECT `+usersColumns+matchesUser+` ORDER BY username LIMIT ? OFFSET ?`), pattern, pattern, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var users []*User
	for rows.Next() {
		u := new(User)
		if err := rows.Scan(u.dests()...); err != nil {
			return nil, fmt.Errorf("list users: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return users, nil
}

// ---- sessions ----

// GetSession returns the session with this token hash, expired or not:
// the caller decides what an expired session means.
func (r *Repository) GetSession(ctx context.Context, tokenHash string) (*Session, error) {
	var s Session
	q := r.d.Rebind(`SELECT token_hash, user_id, expires_at, deadline_unix, ttl_seconds FROM sessions WHERE token_hash = ?`)
	err := r.db.QueryRowContext(ctx, q, tokenHash).Scan(&s.TokenHash, &s.UserID, &s.ExpiresAt, &s.DeadlineUnix, &s.TTLSeconds)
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
	q := r.d.Rebind(`INSERT INTO sessions (token_hash, user_id, expires_at, deadline_unix, ttl_seconds) VALUES (?, ?, ?, ?, ?)`)
	_, err := r.db.ExecContext(ctx, q, s.TokenHash, s.UserID, s.ExpiresAt, s.DeadlineUnix, s.TTLSeconds)
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

// renew never shortens a session when requests overlap. Sessions created
// before the migration have zero TTLSeconds and expire as originally scheduled.
func (r *Repository) renew(ctx context.Context, s *Session, now time.Time) (time.Time, error) {
	ttl := time.Duration(s.TTLSeconds) * time.Second
	if s.ExpiresAt.Sub(now) >= ttl/2 {
		return time.Time{}, nil
	}
	next := now.Add(ttl)
	deadline := time.Unix(s.DeadlineUnix, 0).UTC()
	if next.After(deadline) {
		next = deadline
	}
	if !next.After(s.ExpiresAt) {
		return time.Time{}, nil
	}
	_, err := r.d.Exec(ctx, r.db, `UPDATE sessions SET expires_at = ? WHERE token_hash = ? AND expires_at = ?`, next, s.TokenHash, s.ExpiresAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("renew session: %w", err)
	}
	return next, nil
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

// DeleteUserSessions removes every session of the user.
func (r *Repository) DeleteUserSessions(ctx context.Context, userID int64) error {
	if _, err := r.d.Exec(ctx, r.db, `DELETE FROM sessions WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("delete user sessions: %w", err)
	}
	return nil
}
