package auth

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"go-museion/internal/db"

	_ "modernc.org/sqlite"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1) // every connection to :memory: is its own database
	t.Cleanup(func() { _ = conn.Close() })

	schema, err := os.ReadFile("../../migrations/sqlite/0001_auth.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(string(schema)); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return NewService(conn, db.SQLite)
}

func TestPurgeExpiredSessions(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	repo := NewRepository(svc.conn, svc.dialect)

	u, err := NewUser("alice", "alice@example.com", "hash", RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	sessions := map[string]time.Time{
		"expired-long-ago": now.Add(-48 * time.Hour),
		"expired-just-now": now.Add(-time.Second),
		"still-valid":      now.Add(time.Hour),
	}
	for hash, exp := range sessions {
		if err := repo.CreateSession(ctx, &Session{TokenHash: hash, UserID: u.ID, ExpiresAt: exp}); err != nil {
			t.Fatal(err)
		}
	}

	n, err := svc.PurgeExpiredSessions(ctx)
	if err != nil {
		t.Fatalf("PurgeExpiredSessions: %v", err)
	}
	if n != 2 {
		t.Errorf("purged %d sessions, want 2", n)
	}
	if _, err := repo.GetSession(ctx, "still-valid"); err != nil {
		t.Errorf("valid session was removed: %v", err)
	}
	for _, hash := range []string{"expired-long-ago", "expired-just-now"} {
		if _, err := repo.GetSession(ctx, hash); !errors.Is(err, ErrSessionNotFound) {
			t.Errorf("session %q: got %v, want ErrSessionNotFound", hash, err)
		}
	}
}
