package auth

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/db"

	_ "modernc.org/sqlite"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	return newTestServiceOn(t, conn)
}

// newTestServiceOn is newTestService on an already opened SQLite pool.
func newTestServiceOn(t *testing.T, conn *sql.DB) *Service {
	t.Helper()
	conn.SetMaxOpenConns(1) // every connection to :memory: is its own database
	t.Cleanup(func() { _ = conn.Close() })

	for _, f := range []string{"0001_auth.up.sql", "0006_reader.up.sql", "0010_user_admin.up.sql"} {
		schema, err := os.ReadFile("../../../migrations/sqlite/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(t.Context(), string(schema)); err != nil {
			t.Fatalf("apply %s: %v", f, err)
		}
	}
	svc := NewService(conn, db.SQLite, newFakeOptions())
	if err := svc.InitSetupToken(t.Context(), testSetupToken, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	return svc
}

const (
	testSessionTTL = 3 * time.Hour
	testIP         = "192.0.2.1"
)

// fakeOptions is a settingsapi.Options whose values a test can change.
type fakeOptions struct {
	mu   sync.Mutex
	opts settingsapi.ServerOptions
}

// newFakeOptions returns the defaults of the server options, with
// registration open so tests can create several users.
func newFakeOptions() *fakeOptions {
	return &fakeOptions{opts: settingsapi.ServerOptions{
		ServerName:       "Museion",
		RegistrationOpen: true,
		SessionTTL:       testSessionTTL,
		LoginMaxAttempts: 5,
		LoginLockout:     15 * time.Minute,
	}}
}

func (f *fakeOptions) Current() settingsapi.ServerOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opts
}

// set changes the options in place.
func (f *fakeOptions) set(change func(*settingsapi.ServerOptions)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(&f.opts)
}

// testOptions returns the fake options of a service from newTestService.
func testOptions(svc *Service) *fakeOptions {
	return svc.opts.(*fakeOptions)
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

// startCleanup runs RunSessionCleanup in the background. It returns the log
// output, a cancel function, and a channel closed when the loop returns.
// Call it inside a synctest bubble, and synctest.Wait before reading the log.
func startCleanup(t *testing.T, svc *Service, interval time.Duration) (logs *bytes.Buffer, cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	logs = new(bytes.Buffer)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		svc.RunSessionCleanup(ctx, interval, slog.New(slog.NewTextHandler(logs, nil)))
	}()
	return logs, cancel, finished
}

func TestRunSessionCleanupPurgesNowAndEveryInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const interval = 30 * time.Minute
		svc := newTestService(t)
		repo := NewRepository(svc.conn, svc.dialect)
		alice := createTestUser(t, repo, "alice", RoleUser)
		start := time.Now().UTC()
		createTestSession(t, repo, alice.ID, "expired", start.Add(-time.Minute))
		createTestSession(t, repo, alice.ID, "first-tick", start.Add(10*time.Minute))
		createTestSession(t, repo, alice.ID, "second-tick", start.Add(40*time.Minute))
		createTestSession(t, repo, alice.ID, "valid", start.Add(24*time.Hour))

		logs, _, _ := startCleanup(t, svc, interval)

		// Right away, before any tick.
		synctest.Wait()
		checkSessionExists(t, repo, "expired", false)
		checkSessionExists(t, repo, "first-tick", true)

		// Expired by now, but the tick has not come yet.
		time.Sleep(interval - time.Second)
		synctest.Wait()
		checkSessionExists(t, repo, "first-tick", true)

		time.Sleep(time.Second)
		synctest.Wait()
		checkSessionExists(t, repo, "first-tick", false)
		checkSessionExists(t, repo, "second-tick", true)

		time.Sleep(interval)
		synctest.Wait()
		checkSessionExists(t, repo, "second-tick", false)
		checkSessionExists(t, repo, "valid", true)

		// A purge that removes nothing logs nothing.
		time.Sleep(interval)
		synctest.Wait()
		if got := strings.Count(logs.String(), "purged expired sessions"); got != 3 {
			t.Errorf("logged %d purges, want 3:\n%s", got, logs)
		}
	})
}

func TestRunSessionCleanupRetriesAfterFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const interval = time.Minute
		svc := newTestService(t)
		repo := NewRepository(svc.conn, svc.dialect)
		alice := createTestUser(t, repo, "alice", RoleUser)
		createTestSession(t, repo, alice.ID, "expired", time.Now().UTC().Add(-time.Minute))

		// Purges fail while the table is missing.
		if _, err := svc.conn.ExecContext(t.Context(), `ALTER TABLE sessions RENAME TO sessions_away`); err != nil {
			t.Fatal(err)
		}
		logs, _, done := startCleanup(t, svc, interval)
		synctest.Wait()
		if !strings.Contains(logs.String(), "purge expired sessions failed") {
			t.Errorf("failed purge was not logged:\n%s", logs)
		}
		select {
		case <-done:
			t.Fatal("cleanup stopped after a failed purge")
		default:
		}

		if _, err := svc.conn.ExecContext(t.Context(), `ALTER TABLE sessions_away RENAME TO sessions`); err != nil {
			t.Fatal(err)
		}
		time.Sleep(interval)
		synctest.Wait()
		checkSessionExists(t, repo, "expired", false)
	})
}

func TestRunSessionCleanupStopsOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc := newTestService(t)
		logs, cancel, done := startCleanup(t, svc, time.Hour)
		synctest.Wait() // now waiting for the first tick

		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("cleanup still running after cancel")
		}
		if logs.Len() != 0 {
			t.Errorf("unexpected log output:\n%s", logs)
		}
	})
}

// Shutting down is not a failure: a purge interrupted by the cancelled
// context must not be logged as an error.
func TestRunSessionCleanupCancelledPurgeIsNotLogged(t *testing.T) {
	svc := newTestService(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var logs bytes.Buffer
	svc.RunSessionCleanup(ctx, time.Hour, slog.New(slog.NewTextHandler(&logs, nil)))
	if logs.Len() != 0 {
		t.Errorf("unexpected log output:\n%s", logs.String())
	}
}
