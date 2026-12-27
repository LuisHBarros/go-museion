// Package auth handles accounts, passwords, roles and login sessions. Clients
// authenticate with opaque bearer tokens; the database only stores their hash.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/httpserver"
	"go-museion/internal/platform/limit"
)

// Service implements the account and session rules on top of Repository. It
// holds no per-request state, so one Service can be shared between goroutines.
type Service struct {
	conn    *sql.DB
	dialect db.Dialect
	opts    settingsapi.Options
	limiter *loginLimiter
	hashes  slots // argon2 hashes at once, for the whole server
	// setupHash is the hash of the setup token. Only InitSetupToken changes it.
	setupHash string
	// onLoginFailure may be nil. Only OnLoginFailure changes it.
	onLoginFailure func(reason string)
}

// OnLoginFailure has fn told of each failed login: invalid_credentials, locked_out, or
// error if it was not the client's fault. Call it once, before the first request.
func (s *Service) OnLoginFailure(fn func(reason string)) { s.onLoginFailure = fn }

func (s *Service) loginFailed(reason string) {
	if s.onLoginFailure != nil {
		s.onLoginFailure(reason)
	}
}

// slots is a *limit.Limiter; tests count what is taken.
type slots interface {
	Acquire(ctx context.Context) (release func(), err error)
}

// NewService returns a Service that uses conn. dialect must match the database
// behind conn; db.Open returns the two together. opts gives the server options
// in effect: whether registration is open, the session lifetime and the login
// lockout. They are read on every call, so changes apply at once.
func NewService(conn *sql.DB, dialect db.Dialect, opts settingsapi.Options) *Service {
	return &Service{conn: conn, dialect: dialect, opts: opts, limiter: newLoginLimiter(), hashes: limit.New(maxHashes, hashWait)}
}

// Each argon2 hash takes 19 MiB, and a slot that is not free within hashWait gives
// limit.ErrBusy.
const (
	maxHashes = 2
	hashWait  = 5 * time.Second
)

// Does not compile if the client could no longer get the 503.
const _ = uint64(httpserver.WriteTimeout - hashWait - time.Second)

// hash is hashPassword once there is a free slot.
func (s *Service) hash(ctx context.Context, password string) (string, error) {
	release, err := s.hashes.Acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return hashPassword(password)
}

// verify is verifyPassword once there is a free slot.
func (s *Service) verify(ctx context.Context, password, encoded string) (bool, error) {
	release, err := s.hashes.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	return verifyPassword(password, encoded)
}

// verifyAndHash checks currentPassword against encoded and returns the hash of
// newPassword. It waits for one slot only: two waits could outlast the write timeout.
func (s *Service) verifyAndHash(ctx context.Context, encoded, currentPassword, newPassword string) (string, error) {
	release, err := s.hashes.Acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	ok, err := verifyPassword(currentPassword, encoded)
	if err != nil {
		return "", fmt.Errorf("verify password: %w", err)
	}
	if !ok {
		return "", ErrInvalidCredentials
	}
	if err := verifyPasswordStrength(newPassword); err != nil {
		return "", err
	}
	return hashPassword(newPassword)
}

// ErrRegistrationClosed is returned by Register when users exist and the
// server options do not allow new accounts.
var ErrRegistrationClosed = errors.New("auth: registration is closed")

// ErrInvalidCredentials is returned by Login when the username or password is
// wrong, without saying which, and by ChangePassword when the current password
// is wrong.
var ErrInvalidCredentials = errors.New("user services: Invalid Credentials")

// dummyHash is computed once, on first use, with the same argon2 parameters
// as real hashes.
var dummyHash = sync.OnceValue(func() string {
	h, err := hashPassword("museion-dummy-password")
	if err != nil {
		panic(fmt.Sprintf("auth: dummy hash: %v", err))
	}
	return h
})

// Register validates the input, hashes the password and stores a new user. The
// first user of an empty database gets RoleSudo, all later ones RoleUser. The first
// one needs the setup token, or it returns ErrSetupToken. Once a user exists, the
// token does nothing, and it returns ErrRegistrationClosed unless the server options
// allow registration. It returns ErrUserExists when the username or email is taken, ErrWeakPassword or
// ErrPasswordTooLong for a rejected password, and the errors listed in user.go
// for an invalid username or email.
func (s *Service) Register(ctx context.Context, username, email, password, setupToken string) (*User, error) {
	// Refuse before anything else, so it costs no hashing and does not reveal
	// whether the username or email is taken. createUser checks again inside the
	// transaction.
	if _, err := s.mayRegister(ctx, NewRepository(s.conn, s.dialect), setupToken); err != nil {
		return nil, err
	}
	username, email, hash, err := s.checkAccount(ctx, username, email, password)
	if err != nil {
		return nil, err
	}
	// Serializable, so two registrations on an empty database cannot both
	// see HasUsers == false and both become sudo: the database aborts one of
	// them, and the retry then sees the first user and gets RoleUser.
	var user *User
	err = s.serializable(ctx, func(tx db.Querier) (err error) {
		user, err = s.createUser(ctx, tx, username, email, hash, setupToken)
		return err
	})
	if err != nil {
		return nil, err
	}
	return user, nil
}

// checkAccount returns the normalized username and email and the hash of the
// password, or an error if one of the three is not accepted.
func (s *Service) checkAccount(ctx context.Context, username, email, password string) (name, address, hash string, err error) {
	if name, err = validateUsername(username); err != nil {
		return "", "", "", err
	}
	if address, err = validateEmail(email); err != nil {
		return "", "", "", err
	}
	if err = verifyPasswordStrength(password); err != nil {
		return "", "", "", err
	}
	if hash, err = s.hash(ctx, password); err != nil { // argon2id
		return "", "", "", err
	}
	return name, address, hash, nil
}

// serializable runs fn in a serializable transaction. If the database aborts it to
// keep it serializable, fn runs again, up to maxTxAttempts times in all. It waits
// a little longer each time: Postgres aborts the loser while the winner is still
// committing, and a retry before that ends would only be aborted again.
func (s *Service) serializable(ctx context.Context, fn func(tx db.Querier) error) error {
	opts := &sql.TxOptions{Isolation: sql.LevelSerializable}
	for attempt := 1; ; attempt++ {
		err := db.WithTransaction(ctx, s.conn, opts, fn)
		if err == nil || attempt == maxTxAttempts || !db.IsSerializationFailure(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(txRetryWait << (attempt - 1)):
		}
	}
}

const (
	maxTxAttempts = 5
	txRetryWait   = 10 * time.Millisecond // before the second attempt; then doubles
)

// HasUsers reports whether at least one account exists. Until one does, the
// server needs setup, and whoever has the setup token may register.
func (s *Service) HasUsers(ctx context.Context) (bool, error) {
	return NewRepository(s.conn, s.dialect).HasUsers(ctx)
}

// createUser is Register's transaction body.
func (s *Service) createUser(ctx context.Context, tx db.Querier, username, email, hash, setupToken string) (*User, error) {
	repo := NewRepository(tx, s.dialect)
	// Checked before UserExists, so a closed registration never says which
	// usernames or emails are taken.
	hasUsers, err := s.mayRegister(ctx, repo, setupToken)
	if err != nil {
		return nil, err
	}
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

// Login checks the credentials and opens a session that lasts the SessionTTL
// of the server options. It returns the raw session token, which the caller
// hands to the client once: only its hash is stored, so it cannot be recovered
// later. The client sends it back to authenticate and to Logout.
//
// Login allows LoginMaxAttempts failures per username and ten times that
// per client IP within LoginLockout. At either limit it returns a
// *LockedOutError (matching ErrTooManyAttempts) without checking the password,
// until the oldest of those failures leaves the window. A successful login
// clears the username's failures, not the IP's.
func (s *Service) Login(ctx context.Context, username, password, clientIP string) (token string, session *Session, err error) {
	username = normalize(username)
	opts := s.opts.Current()
	keys := []string{ipKey(clientIP)}
	if username != "" {
		keys = append(keys, usernameKey(username))
	}
	// The attempt is counted as a failure before the password is checked, so
	// parallel requests cannot all get past the lockout; it is given back
	// unless the credentials turn out to be wrong.
	wait, at := s.limiter.reserve(opts.LoginMaxAttempts, opts.LoginLockout, keys...)
	if wait > 0 {
		s.loginFailed("locked_out")
		return "", nil, &LockedOutError{RetryAfter: wait}
	}
	token, session, err = s.login(ctx, username, password, opts.SessionTTL)
	switch {
	case errors.Is(err, ErrInvalidCredentials):
		s.loginFailed("invalid_credentials") // keep the counted failure
	case err == nil:
		s.limiter.release(at, keys...)
		s.limiter.reset(usernameKey(username))
	default:
		s.limiter.release(at, keys...) // not the client's fault
		if ctx.Err() == nil {
			s.loginFailed("error")
		}
	}
	return token, session, err
}

// login is Login without the lockout.
func (s *Service) login(ctx context.Context, username, password string, ttl time.Duration) (token string, session *Session, err error) {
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
	ok, verifyErr := s.verify(ctx, password, hash)
	if verifyErr != nil {
		return "", nil, fmt.Errorf("verify password: %w", verifyErr)
	}
	// A disabled account gets the same answer as a wrong password.
	if user == nil || !ok || user.Disabled() {
		return "", nil, ErrInvalidCredentials
	}

	token = rand.Text() // 130-bit random, opaque; only its hash is stored
	session, err = NewSession(user.ID, hashToken(token), ttl)
	if err != nil {
		return "", nil, fmt.Errorf("new session: %w", err)
	}
	err = db.WithTransaction(ctx, s.conn, nil, func(tx db.Querier) error {
		repo := NewRepository(tx, s.dialect)
		// First, so that no session is made for a password that was reset meanwhile.
		if err := repo.SetLastLogin(ctx, user.ID, user.PasswordHash, db.Now()); err != nil {
			return err
		}
		if err := repo.CreateSession(ctx, session); err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return token, session, nil
}

// Logout ends the session of this raw token. An unknown or already ended
// session is not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	repo := NewRepository(s.conn, s.dialect)
	err := repo.DeleteSession(ctx, hashToken(token))
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// LogoutEverywhere ends every session of the user.
func (s *Service) LogoutEverywhere(ctx context.Context, userID int64) error {
	return NewRepository(s.conn, s.dialect).DeleteUserSessions(ctx, userID)
}

// Authenticate resolves a raw session token to its user. It returns
// ErrSessionNotFound when the token is unknown or expired, or its user is disabled;
// an expired session is deleted on the way out. Expiry is checked here, in Go, rather than in SQL,
// so it behaves the same on every dialect (SQLite stores times as text).
func (s *Service) Authenticate(ctx context.Context, token string) (*User, error) {
	user, _, err := s.authenticate(ctx, token)
	return user, err
}

func (s *Service) authenticate(ctx context.Context, token string) (*User, time.Time, error) {
	if token == "" {
		return nil, time.Time{}, ErrSessionNotFound
	}
	repo := NewRepository(s.conn, s.dialect)
	tokenHash := hashToken(token)
	session, err := repo.GetSession(ctx, tokenHash)
	if err != nil {
		return nil, time.Time{}, err // ErrSessionNotFound or a wrapped DB error
	}
	now := db.Now()
	if !now.Before(session.ExpiresAt) {
		// Best effort: a failed delete still leaves the session unusable.
		_ = repo.DeleteSession(ctx, tokenHash)
		return nil, time.Time{}, ErrSessionNotFound
	}
	user, err := repo.GetUserByID(ctx, session.UserID)
	if errors.Is(err, ErrUserNotFound) {
		// Cascade should prevent this; treat it as a dead session.
		return nil, time.Time{}, ErrSessionNotFound
	}
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("get session user: %w", err)
	}
	if user.Disabled() {
		// Disabling deletes the sessions, but a login can finish just after it.
		return nil, time.Time{}, ErrSessionNotFound
	}
	renewed, err := repo.renew(ctx, session, now)
	if err != nil {
		return nil, time.Time{}, err
	}
	return user, renewed, nil
}

// ChangePassword replaces the password of the user in ctx after checking the
// current one, and ends the user's other sessions. token is the raw token of
// the current session, which stays valid.
func (s *Service) ChangePassword(ctx context.Context, token, currentPassword, newPassword string) error {
	user, ok := UserFromContext(ctx)
	if !ok {
		return ErrSessionNotFound
	}
	hash, err := s.verifyAndHash(ctx, user.PasswordHash, currentPassword, newPassword)
	if err != nil {
		return err
	}
	return db.WithTransaction(ctx, s.conn, nil, func(tx db.Querier) error {
		repo := NewRepository(tx, s.dialect)
		if err := repo.ReplacePasswordHash(ctx, user.ID, user.PasswordHash, hash); err != nil {
			return fmt.Errorf("change password: %w", err)
		}
		return repo.DeleteOtherSessions(ctx, user.ID, hashToken(token))
	})
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func normalize(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
