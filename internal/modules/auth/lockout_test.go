package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
)

const (
	testMaxAttempts = 5
	testLockout     = 15 * time.Minute
)

// fakeClock is a clock that only moves when told to.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (l *loginLimiter) hasKey(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.entries[key]
	return ok
}

// check returns how long the most locked key stays locked, with the
// testLockout window, without counting an attempt. A maxAttempts of zero or
// less turns the limiter off.
func (l *loginLimiter) check(maxAttempts int, keys ...string) time.Duration {
	if maxAttempts <= 0 {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.checkLocked(l.now(), maxAttempts, testLockout, keys)
}

// fail records a failed login for every key.
func (l *loginLimiter) fail(maxAttempts int, window time.Duration, keys ...string) {
	if maxAttempts <= 0 || window <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failLocked(l.now(), maxAttempts, window, keys)
}

func newTestLimiter() (*loginLimiter, *fakeClock) {
	clock := newFakeClock()
	l := newLoginLimiter()
	l.now = clock.Now
	return l, clock
}

// newLockoutService is newTestService with a fake clock on the limiter and a
// registered user alice.
func newLockoutService(t *testing.T) (*Service, *fakeClock) {
	t.Helper()
	svc := newTestService(t)
	clock := newFakeClock()
	svc.limiter.now = clock.Now
	registerTestUser(t, svc, "alice")
	return svc, clock
}

func failLogins(t *testing.T, svc *Service, username, ip string, n int) {
	t.Helper()
	for i := range n {
		if _, _, err := svc.Login(context.Background(), username, "wrong-password-1!", ip); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("failed login %d for %s from %s: %v, want ErrInvalidCredentials", i+1, username, ip, err)
		}
	}
}

func checkLocked(t *testing.T, err error, wantWait time.Duration) {
	t.Helper()
	var locked *LockedOutError
	if !errors.As(err, &locked) || !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("error = %v, want a LockedOutError", err)
	}
	if locked.RetryAfter != wantWait {
		t.Errorf("RetryAfter = %v, want %v", locked.RetryAfter, wantWait)
	}
}

// ---- limiter ----

func TestLimiterLocksAtMaxAttempts(t *testing.T) {
	l, clock := newTestLimiter()
	for i := range testMaxAttempts - 1 {
		l.fail(testMaxAttempts, testLockout, "k")
		clock.Advance(time.Minute)
		if w := l.check(testMaxAttempts, "k"); w != 0 {
			t.Fatalf("locked after %d failures (%v)", i+1, w)
		}
	}
	l.fail(testMaxAttempts, testLockout, "k")
	// The first failure was 4 minutes ago, so the lock lifts in 11.
	if w := l.check(testMaxAttempts, "k"); w != testLockout-4*time.Minute {
		t.Fatalf("wait = %v, want %v", w, testLockout-4*time.Minute)
	}
	if w := l.check(testMaxAttempts, "other"); w != 0 {
		t.Errorf("an unrelated key is locked for %v", w)
	}
	clock.Advance(testLockout - 4*time.Minute - time.Nanosecond)
	if w := l.check(testMaxAttempts, "k"); w != time.Nanosecond {
		t.Errorf("just before the window ends: wait = %v, want 1ns", w)
	}
	// Sliding: the oldest failure leaves the window, the other four stay.
	clock.Advance(time.Nanosecond)
	if w := l.check(testMaxAttempts, "k"); w != 0 {
		t.Errorf("after the oldest failure left the window: wait = %v, want 0", w)
	}
	l.fail(testMaxAttempts, testLockout, "k")
	if l.check(testMaxAttempts, "k") == 0 {
		t.Error("one more failure within the window should lock again")
	}
}

func TestLimiterChecksEveryKey(t *testing.T) {
	l, clock := newTestLimiter()
	for range testMaxAttempts {
		l.fail(testMaxAttempts, testLockout, "a")
	}
	clock.Advance(time.Minute)
	for range testMaxAttempts {
		l.fail(testMaxAttempts, testLockout, "b")
	}
	// The longest wait wins.
	if w := l.check(testMaxAttempts, "a", "b", "c"); w != testLockout {
		t.Errorf("wait = %v, want %v", w, testLockout)
	}
}

func TestLimiterOffWithoutLimits(t *testing.T) {
	l, _ := newTestLimiter()
	for range 10 {
		l.fail(0, testLockout, "k")
		l.fail(testMaxAttempts, 0, "k")
	}
	if n := l.len(); n != 0 {
		t.Errorf("%d entries recorded with the limiter off", n)
	}
	if w := l.check(0, "k"); w != 0 {
		t.Errorf("wait = %v with the limiter off", w)
	}
}

func TestLimiterReset(t *testing.T) {
	l, _ := newTestLimiter()
	for range testMaxAttempts {
		l.fail(testMaxAttempts, testLockout, "k")
	}
	l.reset("k")
	l.reset("unknown")
	if w := l.check(testMaxAttempts, "k"); w != 0 {
		t.Errorf("wait after reset = %v, want 0", w)
	}
}

func TestLimiterCapDropsOldest(t *testing.T) {
	l, clock := newTestLimiter()
	l.limit = 3
	for _, key := range []string{"a", "b", "c"} {
		l.fail(testMaxAttempts, testLockout, key)
		clock.Advance(time.Second)
	}
	l.fail(testMaxAttempts, testLockout, "a") // now b is the oldest
	l.fail(testMaxAttempts, testLockout, "d")
	if n := l.len(); n != 3 {
		t.Fatalf("%d entries, want 3", n)
	}
	for key, want := range map[string]bool{"a": true, "b": false, "c": true, "d": true} {
		if _, ok := l.entries[key]; ok != want {
			t.Errorf("entry %q present = %v, want %v", key, ok, want)
		}
	}
}

func TestLimiterPrune(t *testing.T) {
	l, clock := newTestLimiter()
	l.fail(testMaxAttempts, testLockout, "old")
	clock.Advance(10 * time.Minute)
	l.fail(testMaxAttempts, testLockout, "new")
	clock.Advance(testLockout - 10*time.Minute)
	if n := l.prune(testLockout); n != 1 {
		t.Errorf("pruned %d entries, want 1", n)
	}
	if _, ok := l.entries["new"]; !ok || l.len() != 1 {
		t.Errorf("entries after prune: %v, want only new", l.entries)
	}
}

func TestLimiterKeepsOnlyMaxFailures(t *testing.T) {
	l, _ := newTestLimiter()
	for range 3 * testMaxAttempts {
		l.fail(testMaxAttempts, testLockout, "k")
	}
	if n := len(l.entries["k"].Value.(*lockoutEntry).failures); n != testMaxAttempts {
		t.Errorf("%d failures kept, want %d", n, testMaxAttempts)
	}
}

func TestLimiterConcurrentUse(t *testing.T) {
	l, clock := newTestLimiter()
	l.limit = 50
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 200 {
				key := fmt.Sprintf("k%d", (g*200+i)%80)
				l.fail(testMaxAttempts, testLockout, key)
				l.check(testMaxAttempts, key)
				if i%50 == 0 {
					l.reset(key)
					l.prune(testLockout)
					clock.Advance(time.Second)
				}
			}
		})
	}
	wg.Wait()
	if n := l.len(); n > 50 {
		t.Errorf("%d entries, over the cap of 50", n)
	}
}

// ---- Login ----

func TestLoginLockout(t *testing.T) {
	ctx := context.Background()
	svc, clock := newLockoutService(t)

	failLogins(t, svc, "alice", testIP, testMaxAttempts)
	// Locked even with the right password, from any IP.
	_, _, err := svc.Login(ctx, "Alice", testPassword, testIP)
	checkLocked(t, err, testLockout)
	_, _, err = svc.Login(ctx, "alice", testPassword, "198.51.100.7")
	checkLocked(t, err, testLockout)

	clock.Advance(testLockout)
	if _, _, err := svc.Login(ctx, "alice", testPassword, testIP); err != nil {
		t.Fatalf("login after the window: %v", err)
	}
}

func TestLoginSuccessResetsUsername(t *testing.T) {
	ctx := context.Background()
	svc, _ := newLockoutService(t)

	failLogins(t, svc, "alice", "198.51.100.1", testMaxAttempts-1)
	if _, _, err := svc.Login(ctx, "alice", testPassword, "198.51.100.1"); err != nil {
		t.Fatalf("login: %v", err)
	}
	// The username's count starts over; a new IP keeps the IP count out of it.
	failLogins(t, svc, "alice", "198.51.100.2", testMaxAttempts-1)
	if _, _, err := svc.Login(ctx, "alice", testPassword, "198.51.100.2"); err != nil {
		t.Errorf("login after reset: %v", err)
	}
}

func TestLoginLockoutByIP(t *testing.T) {
	ctx := context.Background()
	svc, _ := newLockoutService(t)
	failLogins(t, svc, "bob", testIP, testMaxAttempts)
	_, _, err := svc.Login(ctx, "bob", testPassword, testIP)
	checkLocked(t, err, testLockout)
	if _, _, err := svc.Login(ctx, "alice", testPassword, testIP); err != nil {
		t.Fatal(err)
	}
	for i := testMaxAttempts; i < 10*testMaxAttempts; i++ {
		failLogins(t, svc, fmt.Sprintf("nobody%d", i), testIP, 1)
	}
	_, _, err = svc.Login(ctx, "alice", testPassword, testIP)
	checkLocked(t, err, testLockout)
	// alice herself has no failures, so another IP gets in.
	if _, _, err := svc.Login(ctx, "alice", testPassword, "198.51.100.7"); err != nil {
		t.Errorf("login from another IP: %v", err)
	}
	// A success does not clear the IP.
	_, _, err = svc.Login(ctx, "alice", testPassword, testIP)
	checkLocked(t, err, testLockout)
}

func TestLoginLockoutFollowsOptions(t *testing.T) {
	ctx := context.Background()
	svc, _ := newLockoutService(t)
	testOptions(svc).set(func(o *settingsapi.ServerOptions) {
		o.LoginMaxAttempts = 3
		o.LoginLockout = time.Minute
	})
	failLogins(t, svc, "alice", testIP, 3)
	_, _, err := svc.Login(ctx, "alice", testPassword, testIP)
	checkLocked(t, err, time.Minute)
}

func TestLoginLockedOutHandler(t *testing.T) {
	svc, clock := newLockoutService(t)
	mux := http.NewServeMux()
	NewHandler(svc, slog.New(slog.DiscardHandler)).Routes(mux)
	login := func(password, remoteAddr string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), "POST", "/auth/login",
			strings.NewReader(`{"username":"alice","password":"`+password+`"}`))
		req.RemoteAddr = remoteAddr
		req.Header.Set("X-Forwarded-For", "203.0.113.9") // must be ignored
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	for range testMaxAttempts {
		if rec := login("wrong-password-1!", "192.0.2.1:1234"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong password: status = %d, want 401", rec.Code)
		}
	}
	clock.Advance(90*time.Second + time.Millisecond)
	rec := login(testPassword, "192.0.2.1:5678")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, body = %s; want 429", rec.Code, rec.Body)
	}
	// 13m29.999s left, rounded up.
	if got := rec.Header().Get("Retry-After"); got != "810" {
		t.Errorf("Retry-After = %q, want 810", got)
	}
	if !svc.limiter.hasKey(ipKey("192.0.2.1")) || svc.limiter.hasKey(ipKey("203.0.113.9")) {
		t.Error("failures should be counted by RemoteAddr, not X-Forwarded-For")
	}
}

func TestRunSessionCleanupPrunesLockouts(t *testing.T) {
	svc, clock := newLockoutService(t)
	failLogins(t, svc, "alice", testIP, 1)
	clock.Advance(testLockout)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // one run, then return
	svc.RunSessionCleanup(ctx, time.Hour, slog.New(slog.NewTextHandler(new(bytes.Buffer), nil)))
	if n := svc.limiter.len(); n != 0 {
		t.Errorf("%d lockout entries left, want 0", n)
	}
}

// Concurrent attempts are counted when they start, so no more than
// LoginMaxAttempts of them get through before any of them fails.
func TestLimiterReserveIsAtomic(t *testing.T) {
	l, _ := newTestLimiter()
	const n = 50
	var wg sync.WaitGroup
	var mu sync.Mutex
	passed := 0
	for range n {
		wg.Go(func() {
			if wait, _ := l.reserve(testMaxAttempts, testLockout, "ip:x", "user:alice"); wait == 0 {
				mu.Lock()
				passed++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if passed != testMaxAttempts {
		t.Errorf("%d of %d concurrent attempts passed, want %d", passed, n, testMaxAttempts)
	}
}

func TestLimiterRelease(t *testing.T) {
	l, clock := newTestLimiter()
	for range testMaxAttempts - 1 {
		l.fail(testMaxAttempts, testLockout, "k")
		clock.Advance(time.Second)
	}
	wait, at := l.reserve(testMaxAttempts, testLockout, "k")
	if wait != 0 || at.IsZero() {
		t.Fatalf("reserve = %v, %v; want a reservation", wait, at)
	}
	if l.check(testMaxAttempts, "k") == 0 {
		t.Fatal("the reservation did not count")
	}
	l.release(at, "k")
	if w := l.check(testMaxAttempts, "k"); w != 0 {
		t.Errorf("after release, check = %v, want 0", w)
	}
	l.release(time.Time{}, "k") // zero: nothing to give back

	// Released down to no failures, the key is forgotten.
	_, at = l.reserve(testMaxAttempts, testLockout, "fresh")
	l.release(at, "fresh")
	if l.hasKey("fresh") {
		t.Error("an entry with no failures left was kept")
	}
}

// A successful login does not count against the client's IP.
func TestLoginSuccessDoesNotCountAgainstIP(t *testing.T) {
	ctx := context.Background()
	svc, _ := newLockoutService(t)
	for range testMaxAttempts * 2 {
		if _, _, err := svc.Login(ctx, "alice", testPassword, testIP); err != nil {
			t.Fatalf("login: %v", err)
		}
	}
	if svc.limiter.hasKey(ipKey(testIP)) {
		t.Error("successful logins were counted against the IP")
	}
}

func TestTrustedProxy(t *testing.T) {
	h := NewHandler(nil, nil, netip.MustParsePrefix("10.0.0.0/8"))
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/", nil)
	r.RemoteAddr = "10.0.0.2:123"
	r.Header.Add("X-Forwarded-For", "192.0.2.1, 203.0.113.7")
	r.Header.Add("X-Forwarded-For", "10.0.0.1")
	if got := h.clientIP(r); got != "203.0.113.7" {
		t.Fatal(got)
	}
}

func TestLockedOutErrorTellsHowLong(t *testing.T) {
	err := &LockedOutError{RetryAfter: 90 * time.Second}
	if !errors.Is(err, ErrTooManyAttempts) || !strings.Contains(err.Error(), "1m30s") {
		t.Errorf("error = %q, want ErrTooManyAttempts with the wait", err)
	}
}
