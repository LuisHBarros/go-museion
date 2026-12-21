package auth

import (
	"container/list"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ErrTooManyAttempts is returned by Login while the username or the client IP
// has had too many failed logins. The error is a *LockedOutError, which says
// how long to wait.
var ErrTooManyAttempts = errors.New("auth: too many failed logins")

// LockedOutError is the error Login returns during a lockout. It matches
// ErrTooManyAttempts with errors.Is.
type LockedOutError struct {
	RetryAfter time.Duration // until the oldest counted failure leaves the window
}

func (e *LockedOutError) Error() string {
	return fmt.Sprintf("%v: retry after %v", ErrTooManyAttempts, e.RetryAfter)
}

// Is makes errors.Is(err, ErrTooManyAttempts) true.
func (e *LockedOutError) Is(target error) bool { return target == ErrTooManyAttempts }

// maxLockoutEntries caps the number of usernames and IPs the limiter tracks,
// so a flood of made-up usernames cannot grow it without bound.
const maxLockoutEntries = 100_000

// loginLimiter counts failed logins per key ("user:<name>" or "ip:<addr>") in
// a sliding window. It is safe for concurrent use.
//
// Entries sit in a list ordered by their last failure, oldest first, so both
// pruning and evicting at the cap take them from the front.
type loginLimiter struct {
	now func() time.Time // the clock; tests replace it

	mu      sync.Mutex
	entries map[string]*list.Element // of *lockoutEntry
	order   *list.List
	limit   int // the cap, maxLockoutEntries outside tests
}

type lockoutEntry struct {
	key      string
	failures []time.Time // oldest first; at most the max attempts last seen
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{
		now:     time.Now,
		entries: make(map[string]*list.Element),
		order:   list.New(),
		limit:   maxLockoutEntries,
	}
}

func usernameKey(username string) string { return "user:" + normalize(username) }
func ipKey(ip string) string             { return "ip:" + ip }

func attemptLimit(key string, attempts int) int {
	if strings.HasPrefix(key, "ip:") {
		return attempts * 10
	}
	return attempts
}

// checkLocked returns how long the most locked key stays locked, or 0 when none
// is. A key is locked once it has maxAttempts failures within window. l.mu must
// be held.
func (l *loginLimiter) checkLocked(now time.Time, maxAttempts int, window time.Duration, keys []string) time.Duration {
	var wait time.Duration
	for _, key := range keys {
		el, ok := l.entries[key]
		if !ok {
			continue
		}
		recent := l.recent(el.Value.(*lockoutEntry), now, window)
		limit := attemptLimit(key, maxAttempts)
		if len(recent) < limit {
			continue
		}
		// The lock lifts when the failure that reached the limit leaves the window.
		w := recent[len(recent)-limit].Add(window).Sub(now)
		wait = max(wait, w)
	}
	return wait
}

// reserve checks and counts in one step: when no key is locked, it counts an
// attempt for every key at once and returns its time, which release takes to
// give the attempt back. Counting before the password is checked means
// concurrent logins cannot all pass the check before any failure is recorded.
// When a key is locked, it returns the wait and counts nothing. A maxAttempts
// or window of zero or less turns the limiter off.
func (l *loginLimiter) reserve(maxAttempts int, window time.Duration, keys ...string) (wait time.Duration, at time.Time) {
	if maxAttempts <= 0 || window <= 0 {
		return 0, time.Time{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if wait := l.checkLocked(now, maxAttempts, window, keys); wait > 0 {
		return wait, time.Time{}
	}
	l.failLocked(now, maxAttempts, window, keys)
	return 0, now
}

// release takes back the attempt reserve counted at time at, for every key
// that still holds it. A zero at does nothing.
func (l *loginLimiter) release(at time.Time, keys ...string) {
	if at.IsZero() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, key := range keys {
		el, ok := l.entries[key]
		if !ok {
			continue
		}
		e := el.Value.(*lockoutEntry)
		for i := len(e.failures) - 1; i >= 0; i-- {
			if e.failures[i].Equal(at) {
				e.failures = append(e.failures[:i], e.failures[i+1:]...)
				break
			}
		}
		if len(e.failures) == 0 {
			l.remove(el)
		}
	}
}

// failLocked records a failed login at now for every key. l.mu must be held.
func (l *loginLimiter) failLocked(now time.Time, maxAttempts int, window time.Duration, keys []string) {
	for _, key := range keys {
		el, ok := l.entries[key]
		if !ok {
			for l.order.Len() >= l.limit {
				l.remove(l.order.Front())
			}
			el = l.order.PushBack(&lockoutEntry{key: key})
			l.entries[key] = el
		} else {
			l.order.MoveToBack(el)
		}
		e := el.Value.(*lockoutEntry)
		e.failures = append(l.recent(e, now, window), now)
		limit := attemptLimit(key, maxAttempts)
		if n := len(e.failures); n > limit {
			e.failures = append(e.failures[:0], e.failures[n-limit:]...)
		}
	}
}

// reset forgets the failures of key.
func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.entries[key]; ok {
		l.remove(el)
	}
}

// prune drops every entry whose last failure is older than window and returns
// how many it dropped.
func (l *loginLimiter) prune(window time.Duration) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := l.now().Add(-window)
	n := 0
	for el := l.order.Front(); el != nil; el = l.order.Front() {
		e := el.Value.(*lockoutEntry)
		if len(e.failures) > 0 && e.failures[len(e.failures)-1].After(cutoff) {
			break // the rest failed later still
		}
		l.remove(el)
		n++
	}
	return n
}

func (l *loginLimiter) len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.order.Len()
}

// recent returns the failures of e that are still within window of now.
func (*loginLimiter) recent(e *lockoutEntry, now time.Time, window time.Duration) []time.Time {
	cutoff := now.Add(-window)
	i := 0
	for i < len(e.failures) && !e.failures[i].After(cutoff) {
		i++
	}
	return e.failures[i:]
}

func (l *loginLimiter) remove(el *list.Element) {
	l.order.Remove(el)
	delete(l.entries, el.Value.(*lockoutEntry).key)
}
