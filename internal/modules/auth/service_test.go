package auth

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/db/dbtest"
)

const testPassword = "some-password-1!"

func registerTestUser(t *testing.T, svc *Service, username string) *User {
	t.Helper()
	u, err := svc.Register(context.Background(), username, username+"@example.com", testPassword, testSetupToken)
	if err != nil {
		t.Fatalf("register %s: %v", username, err)
	}
	return u
}

// dropSessions makes every later query on sessions fail.
func dropSessions(t *testing.T, svc *Service) {
	t.Helper()
	if _, err := svc.conn.ExecContext(t.Context(), `DROP TABLE sessions`); err != nil {
		t.Fatal(err)
	}
}

// ---- Register ----

func TestRegister(t *testing.T) {
	svc := newTestService(t)
	repo := NewRepository(svc.conn, svc.dialect)

	u, err := svc.Register(context.Background(), "  Alice ", " Alice@Example.COM ", testPassword, testSetupToken)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if u.Username != "alice" || u.Email != "alice@example.com" {
		t.Errorf("user = %q, %q; want normalized username and email", u.Username, u.Email)
	}
	stored, err := repo.GetUserByUsername(context.Background(), "alice")
	if err != nil {
		t.Fatalf("user was not stored: %v", err)
	}
	checkUser(t, stored, u)
	if ok, err := verifyPassword(testPassword, stored.PasswordHash); err != nil || !ok {
		t.Errorf("stored hash does not verify: %v, %v", ok, err)
	}
}

func TestRegisterOnlyFirstUserIsSudo(t *testing.T) {
	svc := newTestService(t)
	if u := registerTestUser(t, svc, "alice"); u.Role != RoleSudo {
		t.Errorf("first user role = %q, want %q", u.Role, RoleSudo)
	}
	for _, name := range []string{"bobby", "carol"} {
		if u := registerTestUser(t, svc, name); u.Role != RoleUser {
			t.Errorf("%s role = %q, want %q", name, u.Role, RoleUser)
		}
	}
}

func TestRegisterInvalidInput(t *testing.T) {
	svc := newTestService(t)
	tests := []struct {
		name     string
		username string
		email    string
		password string
		want     error
	}{
		{"empty username", " ", "alice@example.com", testPassword, ErrEmptyUsernameOnUser},
		{"special char in username", "al ice", "alice@example.com", testPassword, ErrUsernameSpecialChar},
		{"accent in username", "alicé", "alice@example.com", testPassword, ErrUsernameHasAccent},
		{"empty email", "alice", "", testPassword, ErrEmptyEmailOnUser},
		{"invalid email", "alice", "alice.example.com", testPassword, ErrInvalidEmail},
		{"weak password", "alice", "alice@example.com", "password", ErrWeakPassword},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := svc.Register(context.Background(), tt.username, tt.email, tt.password, testSetupToken)
			if u != nil || !errors.Is(err, tt.want) {
				t.Errorf("Register = %v, %v; want nil, %v", u, err, tt.want)
			}
		})
	}
	if has, err := NewRepository(svc.conn, svc.dialect).HasUsers(context.Background()); err != nil || has {
		t.Errorf("HasUsers = %v, %v; want no user stored", has, err)
	}
}

func TestRegisterDuplicate(t *testing.T) {
	svc := newTestService(t)
	registerTestUser(t, svc, "alice")
	tests := []struct {
		name, username, email string
	}{
		{"same username", "alice", "other@example.com"},
		{"same email", "other", "alice@example.com"},
		{"different case", "ALICE", "other@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := svc.Register(context.Background(), tt.username, tt.email, testPassword, testSetupToken)
			if u != nil || !errors.Is(err, ErrUserExists) {
				t.Errorf("Register = %v, %v; want nil, ErrUserExists", u, err)
			}
		})
	}
}

// flakyConnector opens in-memory SQLite connections whose first failures
// transactions fail to begin with err.
type flakyConnector struct {
	sqlite   driver.Driver
	file     string
	err      error
	failures int
	begins   int
}

func (c *flakyConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.sqlite.Open(c.file)
	if err != nil {
		return nil, err
	}
	return &flakyConn{Conn: conn, c: c}, nil
}

type flakyConn struct {
	driver.Conn
	c *flakyConnector
}

func (c *flakyConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	c.c.begins++
	if c.c.begins <= c.c.failures {
		return nil, c.c.err
	}
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}

func (c *flakyConnector) Driver() driver.Driver { return c.sqlite }

func TestRegisterRetriesSerializationFailures(t *testing.T) {
	dbtest.SQLiteOnly(t, "the failures come from a fake driver around it")
	serialization := &pgconn.PgError{Code: "40001"}
	other := errors.New("disk on fire")
	tests := []struct {
		name       string
		err        error
		failures   int
		wantBegins int
		wantErr    error
	}{
		{"succeeds on the last attempt", serialization, maxTxAttempts - 1, maxTxAttempts, nil},
		{"gives up after the last attempt", serialization, maxTxAttempts, maxTxAttempts, serialization},
		{"other errors are not retried", other, 1, 1, other},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			options := dbtest.Migrated(t)
			conn, dialect := dbtest.Connect(t, options)
			c := &flakyConnector{sqlite: conn.Driver(), file: options.Name, err: tt.err, failures: tt.failures}
			flaky := sql.OpenDB(c)
			t.Cleanup(func() { _ = flaky.Close() })
			svc := newTestServiceOn(t, flaky, dialect)

			u, err := svc.Register(context.Background(), "alice", "alice@example.com", testPassword, testSetupToken)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Register error = %v, want %v", err, tt.wantErr)
			}
			if (u != nil) != (tt.wantErr == nil) {
				t.Errorf("Register user = %v with error %v", u, err)
			}
			if c.begins != tt.wantBegins {
				t.Errorf("ran %d transactions, want %d", c.begins, tt.wantBegins)
			}
		})
	}
}

// ---- Login and Logout ----

func TestLogin(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	alice := registerTestUser(t, svc, "alice")

	token, session, err := svc.Login(ctx, " ALICE ", testPassword, testIP)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if session.UserID != alice.ID {
		t.Errorf("session user = %d, want %d", session.UserID, alice.ID)
	}
	// Only the hash of the token may reach the database.
	if token == "" || session.TokenHash != hashToken(token) {
		t.Errorf("token %q does not match the session hash %q", token, session.TokenHash)
	}
	repo := NewRepository(svc.conn, svc.dialect)
	checkSessionExists(t, repo, hashToken(token), true)
	checkSessionExists(t, repo, token, false)

	second, _, err := svc.Login(ctx, "alice", testPassword, testIP)
	if err != nil {
		t.Fatalf("second Login: %v", err)
	}
	if second == token {
		t.Error("two logins returned the same token")
	}
}

func TestLoginInvalidCredentials(t *testing.T) {
	svc := newTestService(t)
	registerTestUser(t, svc, "alice")
	tests := []struct {
		name, username, password string
	}{
		{"wrong password", "alice", "wrong-password-1!"},
		{"unknown user", "nobody", testPassword},
		// The password behind dummyHash must not open a session.
		{"unknown user with dummy password", "nobody", "museion-dummy-password"},
		{"empty username", "  ", testPassword},
		{"empty password", "alice", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			token, session, err := svc.Login(context.Background(), tt.username, tt.password, testIP)
			if token != "" || session != nil || !errors.Is(err, ErrInvalidCredentials) {
				t.Errorf("Login = %q, %v, %v; want ErrInvalidCredentials only", token, session, err)
			}
		})
	}
}

func TestLoginInternalErrors(t *testing.T) {
	tests := []struct {
		name     string
		breakSQL string
	}{
		{"query user", `ALTER TABLE users RENAME TO users_away`},
		{"corrupt password hash", `UPDATE users SET password_hash = 'garbage'`},
		{"create session", `DROP TABLE sessions`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t)
			registerTestUser(t, svc, "alice")
			if _, err := svc.conn.ExecContext(t.Context(), tt.breakSQL); err != nil {
				t.Fatal(err)
			}
			token, session, err := svc.Login(context.Background(), "alice", testPassword, testIP)
			if err == nil || errors.Is(err, ErrInvalidCredentials) {
				t.Errorf("error = %v, want one other than ErrInvalidCredentials", err)
			}
			if token != "" || session != nil {
				t.Errorf("Login returned %q, %v with an error", token, session)
			}
		})
	}
}

func TestLogout(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	repo := NewRepository(svc.conn, svc.dialect)
	alice := createTestUser(t, repo, "alice", RoleUser)
	expiresAt := time.Now().UTC().Add(time.Hour)
	createTestSession(t, repo, alice.ID, hashToken("laptop"), expiresAt)
	createTestSession(t, repo, alice.ID, hashToken("phone"), expiresAt)

	if err := svc.Logout(ctx, "laptop"); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "laptop"); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("after logout: got %v, want ErrSessionNotFound", err)
	}
	if _, err := svc.Authenticate(ctx, "phone"); err != nil {
		t.Errorf("logout ended another session: %v", err)
	}
	if err := svc.Logout(ctx, "laptop"); err != nil {
		t.Errorf("second logout: got %v, want nil", err)
	}

	dropSessions(t, svc)
	if err := svc.Logout(ctx, "phone"); err == nil {
		t.Error("Logout succeeded on a failing database")
	}
}

// ---- Authenticate ----

func TestAuthenticate(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	repo := NewRepository(svc.conn, svc.dialect)
	alice := createTestUser(t, repo, "alice", RoleUser)
	expiresAt := time.Now().UTC().Add(time.Hour)
	createTestSession(t, repo, alice.ID, hashToken("token"), expiresAt)
	if svc.dialect == db.SQLite { // the others never let a session outlive its user
		if _, err := svc.conn.ExecContext(ctx, `PRAGMA foreign_keys = 0`); err != nil {
			t.Fatal(err)
		}
		createTestSession(t, repo, alice.ID+1, hashToken("orphan"), expiresAt)
	}

	got, err := svc.Authenticate(ctx, "token")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	checkUser(t, got, alice)

	for name, token := range map[string]string{
		"empty token":        "",
		"unknown token":      "unknown",
		"hash used as token": hashToken("token"),
		"user is gone":       "orphan",
	} {
		t.Run(name, func(t *testing.T) {
			if u, err := svc.Authenticate(ctx, token); u != nil || !errors.Is(err, ErrSessionNotFound) {
				t.Errorf("Authenticate = %v, %v; want nil, ErrSessionNotFound", u, err)
			}
		})
	}
}

func TestAuthenticateExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		svc := newTestService(t)
		repo := NewRepository(svc.conn, svc.dialect)
		alice := createTestUser(t, repo, "alice", RoleUser)
		createTestSession(t, repo, alice.ID, hashToken("token"), time.Now().UTC().Add(testSessionTTL))

		time.Sleep(testSessionTTL - time.Nanosecond)
		if _, err := svc.Authenticate(ctx, "token"); err != nil {
			t.Fatalf("just before expiry: %v", err)
		}
		time.Sleep(time.Nanosecond)
		if _, err := svc.Authenticate(ctx, "token"); !errors.Is(err, ErrSessionNotFound) {
			t.Errorf("at expiry: got %v, want ErrSessionNotFound", err)
		}
		checkSessionExists(t, repo, hashToken("token"), false)
	})
}

func TestAuthenticateDatabaseError(t *testing.T) {
	for _, table := range []string{"users", "sessions"} {
		t.Run(table, func(t *testing.T) {
			svc := newTestService(t)
			repo := NewRepository(svc.conn, svc.dialect)
			alice := createTestUser(t, repo, "alice", RoleUser)
			createTestSession(t, repo, alice.ID, hashToken("token"), time.Now().UTC().Add(time.Hour))
			if _, err := svc.conn.ExecContext(t.Context(), `ALTER TABLE `+table+` RENAME TO away`); err != nil {
				t.Fatal(err)
			}
			if u, err := svc.Authenticate(context.Background(), "token"); u != nil || err == nil || errors.Is(err, ErrSessionNotFound) {
				t.Errorf("Authenticate = %v, %v; want an error other than ErrSessionNotFound", u, err)
			}
		})
	}
}

// ---- ChangePassword ----
// The successful change is covered by TestChangePasswordEndsOtherSessions.

func TestChangePasswordErrors(t *testing.T) {
	svc := newTestService(t)
	alice := registerTestUser(t, svc, "alice")
	aliceCtx := context.WithValue(context.Background(), ctxKey{}, alice)
	corrupt := *alice
	corrupt.PasswordHash = "garbage"

	tests := []struct {
		name        string
		ctx         context.Context
		current     string
		newPassword string
		want        error
	}{
		{"no user in context", context.Background(), testPassword, "new-password-2!", ErrSessionNotFound},
		{"wrong current password", aliceCtx, "wrong-password-1!", "new-password-2!", ErrInvalidCredentials},
		{"weak new password", aliceCtx, testPassword, "password", ErrWeakPassword},
		{"too long new password", aliceCtx, testPassword, "a1!" + strings.Repeat("x", maxPasswordLen), ErrPasswordTooLong},
		{"corrupt stored hash", context.WithValue(context.Background(), ctxKey{}, &corrupt), testPassword, "new-password-2!", ErrInvalidHash},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := svc.ChangePassword(tt.ctx, "token", tt.current, tt.newPassword); !errors.Is(err, tt.want) {
				t.Errorf("ChangePassword = %v, want %v", err, tt.want)
			}
		})
	}
	checkStoredHash(t, svc, alice)
}

// If the other sessions cannot be ended, the password must not change either.
func TestChangePasswordRollsBack(t *testing.T) {
	svc := newTestService(t)
	alice := registerTestUser(t, svc, "alice")
	dropSessions(t, svc)

	ctx := context.WithValue(context.Background(), ctxKey{}, alice)
	if err := svc.ChangePassword(ctx, "token", testPassword, "new-password-2!"); err == nil {
		t.Fatal("ChangePassword succeeded without a sessions table")
	}
	checkStoredHash(t, svc, alice)
}

// checkStoredHash checks that u's password hash in the database is still the
// one in u.
func checkStoredHash(t *testing.T, svc *Service, u *User) {
	t.Helper()
	stored, err := NewRepository(svc.conn, svc.dialect).GetUserByID(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.PasswordHash != u.PasswordHash {
		t.Error("stored password hash changed")
	}
}
