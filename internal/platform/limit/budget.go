package limit

import (
	"context"
	"sync"
	"time"
)

// Budget shares a number of bytes between the things that hold memory at once. It is
// safe for concurrent use.
type Budget struct {
	size func() int64
	wait time.Duration

	mu    sync.Mutex
	used  int64
	freed chan struct{} // closed, and replaced, when bytes come back
}

// NewBudget returns a Budget of as many bytes as size gives. size is asked at each
// Take, so a change applies to the next one. Take waits at most wait for room, which
// must be less than the server's write timeout, or the client would never get the
// answer.
func NewBudget(size func() int64, wait time.Duration) *Budget {
	return &Budget{size: size, wait: wait, freed: make(chan struct{})}
}

// Take sets n bytes aside, which the caller gives back with Release. It returns ErrBusy
// if there is no room in time, and the error of ctx if that ends first.
func (b *Budget) Take(ctx context.Context, n int64) (*Lease, error) {
	timer := time.NewTimer(b.wait)
	defer timer.Stop()
	for {
		freed := b.try(n)
		if freed == nil {
			return &Lease{budget: b, n: n}, nil
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, ErrBusy
		}
	}
}

// try takes n bytes, or returns the channel that tells when to try again.
func (b *Budget) try(n int64) <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used+n > b.size() {
		return b.freed
	}
	b.used += n
	return nil
}

func (b *Budget) give(n int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used -= n
	close(b.freed)
	b.freed = make(chan struct{})
}

// Lease is what one Take set aside. It is not safe for concurrent use.
type Lease struct {
	budget *Budget
	n      int64
}

// Shrink gives back all but n bytes. It never takes more.
func (l *Lease) Shrink(n int64) {
	if n >= l.n {
		return
	}
	back := l.n - n
	l.n = n // before give, which wakes whoever may look
	l.budget.give(back)
}

// Release gives back what is left. A second call does nothing.
func (l *Lease) Release() { l.Shrink(0) }
