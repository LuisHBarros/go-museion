package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func newTestRepository(t *testing.T) *Repository {
	t.Helper()
	svc := newTestService(t)
	return NewRepository(svc.conn, svc.dialect)
}

// testTime is a fixed UTC time with microseconds, the precision that every
// supported database keeps.
var testTime = time.Date(2026, 3, 14, 15, 9, 26, 535897000, time.UTC)

func createTestUser(t *testing.T, repo *Repository, username string, role Role) *User {
	t.Helper()
	u := &User{
		Username:     username,
		Email:        username + "@example.com",
		PasswordHash: "hash-of-" + username,
		Role:         role,
		CreatedAt:    testTime,
	}
	if err := repo.CreateUser(context.Background(), u); err != nil {
		t.Fatalf("create user %s: %v", username, err)
	}
	return u
}

func createTestSession(t *testing.T, repo *Repository, userID int64, tokenHash string, expiresAt time.Time) {
	t.Helper()
	s := &Session{TokenHash: tokenHash, UserID: userID, ExpiresAt: expiresAt}
	if err := repo.CreateSession(context.Background(), s); err != nil {
		t.Fatalf("create session %s: %v", tokenHash, err)
	}
}

func checkSessionExists(t *testing.T, repo *Repository, tokenHash string, want bool) {
	t.Helper()
	_, err := repo.GetSession(context.Background(), tokenHash)
	if want && err != nil {
		t.Errorf("session %q: got %v, want it to exist", tokenHash, err)
	}
	if !want && !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("session %q: got %v, want ErrSessionNotFound", tokenHash, err)
	}
}

func checkUser(t *testing.T, got, want *User) {
	t.Helper()
	if !got.CreatedAt.Equal(want.CreatedAt) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, want.CreatedAt)
	}
	g, w := *got, *want
	g.CreatedAt, w.CreatedAt = time.Time{}, time.Time{}
	if g != w {
		t.Errorf("user = %+v, want %+v", g, w)
	}
}

// ---- users ----

func TestRepositoryCreateAndGetUser(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepository(t)
	alice := createTestUser(t, repo, "alice", RoleUser)
	bobby := createTestUser(t, repo, "bobby", RoleSudo)

	if alice.ID <= 0 || bobby.ID <= 0 || alice.ID == bobby.ID {
		t.Fatalf("IDs = %d, %d; want distinct positive IDs", alice.ID, bobby.ID)
	}
	for _, want := range []*User{alice, bobby} {
		t.Run(want.Username, func(t *testing.T) {
			byName, err := repo.GetUserByUsername(ctx, want.Username)
			if err != nil {
				t.Fatalf("GetUserByUsername: %v", err)
			}
			checkUser(t, byName, want)

			byID, err := repo.GetUserByID(ctx, want.ID)
			if err != nil {
				t.Fatalf("GetUserByID: %v", err)
			}
			checkUser(t, byID, want)
		})
	}
}

func TestRepositoryGetUserNotFound(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepository(t)
	alice := createTestUser(t, repo, "alice", RoleUser)

	if u, err := repo.GetUserByUsername(ctx, "nobody"); u != nil || !errors.Is(err, ErrUserNotFound) {
		t.Errorf("GetUserByUsername = %v, %v; want nil, ErrUserNotFound", u, err)
	}
	if u, err := repo.GetUserByID(ctx, alice.ID+1); u != nil || !errors.Is(err, ErrUserNotFound) {
		t.Errorf("GetUserByID = %v, %v; want nil, ErrUserNotFound", u, err)
	}
}

func TestRepositoryCreateUserDuplicate(t *testing.T) {
	tests := []struct {
		name     string
		username string
		email    string
	}{
		{"same username", "alice", "other@example.com"},
		{"same email", "other", "alice@example.com"},
		{"same username and email", "alice", "alice@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newTestRepository(t)
			createTestUser(t, repo, "alice", RoleUser)

			u := &User{Username: tt.username, Email: tt.email, PasswordHash: "hash", Role: RoleUser, CreatedAt: testTime}
			if err := repo.CreateUser(context.Background(), u); !errors.Is(err, ErrUserExists) {
				t.Errorf("CreateUser = %v, want ErrUserExists", err)
			}
			if u.ID != 0 {
				t.Errorf("ID = %d after a failed create, want 0", u.ID)
			}
		})
	}
}

// Only unique violations mean the user exists; other constraint failures must
// not be reported as a taken username.
func TestRepositoryCreateUserInvalidRole(t *testing.T) {
	repo := newTestRepository(t)
	u := &User{Username: "alice", Email: "alice@example.com", PasswordHash: "hash", Role: "admin", CreatedAt: testTime}
	err := repo.CreateUser(context.Background(), u)
	if err == nil || errors.Is(err, ErrUserExists) {
		t.Errorf("CreateUser = %v, want an error other than ErrUserExists", err)
	}
}

func TestRepositoryHasUsers(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepository(t)

	if got, err := repo.HasUsers(ctx); err != nil || got {
		t.Errorf("HasUsers on an empty table = %v, %v; want false, nil", got, err)
	}
	createTestUser(t, repo, "alice", RoleUser)
	if got, err := repo.HasUsers(ctx); err != nil || !got {
		t.Errorf("HasUsers = %v, %v; want true, nil", got, err)
	}
}

func TestRepositoryUserExists(t *testing.T) {
	repo := newTestRepository(t)
	createTestUser(t, repo, "alice", RoleUser)

	tests := []struct {
		name     string
		username string
		email    string
		want     bool
	}{
		{"both match", "alice", "alice@example.com", true},
		{"username matches", "alice", "other@example.com", true},
		{"email matches", "other", "alice@example.com", true},
		{"neither matches", "other", "other@example.com", false},
		{"values swapped", "alice@example.com", "alice", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.UserExists(context.Background(), tt.username, tt.email)
			if err != nil {
				t.Fatalf("UserExists: %v", err)
			}
			if got != tt.want {
				t.Errorf("UserExists(%q, %q) = %v, want %v", tt.username, tt.email, got, tt.want)
			}
		})
	}
}

func TestRepositoryUpdatePasswordHash(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepository(t)
	alice := createTestUser(t, repo, "alice", RoleUser)
	bobby := createTestUser(t, repo, "bobby", RoleUser)

	if err := repo.UpdatePasswordHash(ctx, alice.ID, "new-hash"); err != nil {
		t.Fatalf("UpdatePasswordHash: %v", err)
	}
	alice.PasswordHash = "new-hash"
	// Only alice's hash changes: her other fields and bobby stay the same.
	for _, want := range []*User{alice, bobby} {
		got, err := repo.GetUserByID(ctx, want.ID)
		if err != nil {
			t.Fatal(err)
		}
		checkUser(t, got, want)
	}
}

// ---- sessions ----

func TestRepositoryCreateAndGetSession(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepository(t)
	alice := createTestUser(t, repo, "alice", RoleUser)

	// testTime + 100 years is valid and year 2000 is expired: GetSession must
	// return both.
	for name, expiresAt := range map[string]time.Time{
		"valid":   testTime.AddDate(100, 0, 0),
		"expired": time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		t.Run(name, func(t *testing.T) {
			createTestSession(t, repo, alice.ID, name, expiresAt)
			got, err := repo.GetSession(ctx, name)
			if err != nil {
				t.Fatalf("GetSession: %v", err)
			}
			if got.TokenHash != name || got.UserID != alice.ID || !got.ExpiresAt.Equal(expiresAt) {
				t.Errorf("session = %+v, want {%s %d %v}", *got, name, alice.ID, expiresAt)
			}
		})
	}
}

func TestRepositoryGetSessionNotFound(t *testing.T) {
	repo := newTestRepository(t)
	s, err := repo.GetSession(context.Background(), "missing")
	if s != nil || !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("GetSession = %v, %v; want nil, ErrSessionNotFound", s, err)
	}
}

func TestRepositoryCreateSessionDuplicate(t *testing.T) {
	repo := newTestRepository(t)
	alice := createTestUser(t, repo, "alice", RoleUser)
	createTestSession(t, repo, alice.ID, "token", testTime)

	s := &Session{TokenHash: "token", UserID: alice.ID, ExpiresAt: testTime}
	if err := repo.CreateSession(context.Background(), s); err == nil {
		t.Error("CreateSession with a duplicate token hash succeeded")
	}
}

func TestRepositoryDeleteExpiredSessions(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepository(t)
	alice := createTestUser(t, repo, "alice", RoleUser)
	createTestSession(t, repo, alice.ID, "before", testTime.Add(-time.Microsecond))
	createTestSession(t, repo, alice.ID, "exactly-now", testTime)
	createTestSession(t, repo, alice.ID, "after", testTime.Add(time.Microsecond))

	// The same instant in another zone: it must be converted to UTC, or the
	// text comparison in SQLite would keep the expired sessions.
	now := testTime.In(time.FixedZone("UTC-3", -3*60*60))
	n, err := repo.DeleteExpiredSessions(ctx, now)
	if err != nil {
		t.Fatalf("DeleteExpiredSessions: %v", err)
	}
	if n != 2 {
		t.Errorf("deleted %d sessions, want 2", n)
	}
	checkSessionExists(t, repo, "before", false)
	checkSessionExists(t, repo, "exactly-now", false)
	checkSessionExists(t, repo, "after", true)

	if n, err := repo.DeleteExpiredSessions(ctx, now); err != nil || n != 0 {
		t.Errorf("second DeleteExpiredSessions = %d, %v; want 0, nil", n, err)
	}
}

func TestRepositoryDeleteSession(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepository(t)
	alice := createTestUser(t, repo, "alice", RoleUser)
	createTestSession(t, repo, alice.ID, "first", testTime)
	createTestSession(t, repo, alice.ID, "second", testTime)

	if err := repo.DeleteSession(ctx, "first"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	checkSessionExists(t, repo, "first", false)
	checkSessionExists(t, repo, "second", true)

	if err := repo.DeleteSession(ctx, "first"); err != nil {
		t.Errorf("deleting a missing session: got %v, want nil", err)
	}
}

func TestRepositoryDeleteOtherSessions(t *testing.T) {
	repo := newTestRepository(t)
	alice := createTestUser(t, repo, "alice", RoleUser)
	bobby := createTestUser(t, repo, "bobby", RoleUser)
	createTestSession(t, repo, alice.ID, "alice-current", testTime)
	createTestSession(t, repo, alice.ID, "alice-phone", testTime)
	createTestSession(t, repo, alice.ID, "alice-laptop", testTime)
	createTestSession(t, repo, bobby.ID, "bobby-current", testTime)

	if err := repo.DeleteOtherSessions(context.Background(), alice.ID, "alice-current"); err != nil {
		t.Fatalf("DeleteOtherSessions: %v", err)
	}
	checkSessionExists(t, repo, "alice-current", true)
	checkSessionExists(t, repo, "alice-phone", false)
	checkSessionExists(t, repo, "alice-laptop", false)
	checkSessionExists(t, repo, "bobby-current", true)
}

// A failing database must surface as its own error, wrapped, and never as
// "not found" or "already exists".
func TestRepositoryWrapsDatabaseErrors(t *testing.T) {
	repo := newTestRepository(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name string
		call func() error
	}{
		{"CreateUser", func() error {
			return repo.CreateUser(ctx, &User{Username: "alice", Email: "alice@example.com", PasswordHash: "hash", Role: RoleUser, CreatedAt: testTime})
		}},
		{"HasUsers", func() error { _, err := repo.HasUsers(ctx); return err }},
		{"UserExists", func() error { _, err := repo.UserExists(ctx, "alice", "alice@example.com"); return err }},
		{"GetUserByUsername", func() error { _, err := repo.GetUserByUsername(ctx, "alice"); return err }},
		{"GetUserByID", func() error { _, err := repo.GetUserByID(ctx, 1); return err }},
		{"UpdatePasswordHash", func() error { return repo.UpdatePasswordHash(ctx, 1, "hash") }},
		{"GetSession", func() error { _, err := repo.GetSession(ctx, "token"); return err }},
		{"CreateSession", func() error {
			return repo.CreateSession(ctx, &Session{TokenHash: "token", UserID: 1, ExpiresAt: testTime})
		}},
		{"DeleteExpiredSessions", func() error { _, err := repo.DeleteExpiredSessions(ctx, testTime); return err }},
		{"DeleteSession", func() error { return repo.DeleteSession(ctx, "token") }},
		{"DeleteOtherSessions", func() error { return repo.DeleteOtherSessions(ctx, 1, "token") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, context.Canceled) {
				t.Errorf("got %v, want context.Canceled", err)
			}
		})
	}
}
