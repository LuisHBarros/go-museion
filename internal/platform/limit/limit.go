// Package limit keeps the whole server within the memory and the disk of a small
// host, however many requests come at once.
package limit

import (
	"context"
	"errors"
	"time"
)

// ErrBusy means there was no free slot within the wait of a Limiter. The caller can
// try again later.
var ErrBusy = errors.New("limit: too many at once")

// Limiter lets a number of things happen at once. A nil Limiter has no limit. It is
// safe for concurrent use.
type Limiter struct {
	slots chan struct{}
	wait  time.Duration
}

// New returns a Limiter with n slots. Acquire waits at most wait for a free one,
// which must be less than the server's write timeout, or the client would never get
// the answer.
func New(n int, wait time.Duration) *Limiter {
	return &Limiter{slots: make(chan struct{}, n), wait: wait}
}

// Acquire takes a slot, which the caller gives back by calling release once. It
// returns ErrBusy if none gets free in time, and the error of ctx if that ends first.
func (l *Limiter) Acquire(ctx context.Context) (release func(), err error) {
	if l == nil {
		return func() { /* no slot was taken */ }, nil
	}
	release = func() { <-l.slots }
	select {
	case l.slots <- struct{}{}:
		return release, nil
	default:
	}
	if l.wait <= 0 {
		return nil, ErrBusy
	}
	timer := time.NewTimer(l.wait)
	defer timer.Stop()
	select {
	case l.slots <- struct{}{}:
		return release, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, ErrBusy
	}
}
