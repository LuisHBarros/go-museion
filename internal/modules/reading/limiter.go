package reading

import (
	"sync"
	"time"
)

// A user can save maxSaves times within saveWindow. A reader needs one save every
// few seconds; the limit stops a broken client from keeping the database busy.
const (
	maxSaves   = 2
	saveWindow = time.Second
)

// saveLimiter counts the saves of each user in a sliding window, like the login
// lockout of auth. It is safe for concurrent use.
type saveLimiter struct {
	mu    sync.Mutex
	saves map[int64][]time.Time // oldest first, at most maxSaves
	swept time.Time
}

func newSaveLimiter() *saveLimiter { return &saveLimiter{saves: make(map[int64][]time.Time)} }

// allow counts a save and reports whether the user can make it. A refused save does
// not count, so a client that keeps trying still gets through at the limit.
func (l *saveLimiter) allow(userID int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	l.sweep(now)
	saves := l.saves[userID]
	if len(saves) == maxSaves {
		if now.Sub(saves[0]) < saveWindow {
			return false
		}
		saves = append(saves[:0], saves[1:]...)
	}
	l.saves[userID] = append(saves, now)
	return true
}

// sweep forgets, once a minute, the users who no longer save. l.mu must be held.
func (l *saveLimiter) sweep(now time.Time) {
	if now.Sub(l.swept) < time.Minute {
		return
	}
	l.swept = now
	for userID, saves := range l.saves {
		if now.Sub(saves[len(saves)-1]) >= saveWindow {
			delete(l.saves, userID)
		}
	}
}
