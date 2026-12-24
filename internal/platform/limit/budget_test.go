package limit

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		size := int64(100)
		b := NewBudget(func() int64 { return size }, 5*time.Second)
		first, err := b.Take(t.Context(), 60)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := b.Take(t.Context(), 60); !errors.Is(err, ErrBusy) || time.Since(start) != 5*time.Second {
			t.Errorf("full: %v after %v, want ErrBusy after 5s", err, time.Since(start))
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := b.Take(ctx, 60); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("client gone: %v, want the error of its context", err)
		}

		// What is given back is free for a request that waits.
		time.AfterFunc(time.Second, func() { first.Shrink(10) })
		second, err := b.Take(t.Context(), 90)
		if err != nil {
			t.Fatalf("after Shrink: %v", err)
		}
		second.Shrink(1000) // never takes more
		second.Release()
		second.Release() // gives back once
		first.Release()

		all, err := b.Take(t.Context(), 100)
		if err != nil {
			t.Fatalf("all free: %v", err)
		}
		if _, err := b.Take(t.Context(), 1); !errors.Is(err, ErrBusy) {
			t.Errorf("released twice: %v, want ErrBusy", err)
		}
		size = 101 // a larger budget applies to the next Take
		one, err := b.Take(t.Context(), 1)
		if err != nil {
			t.Fatalf("larger budget: %v", err)
		}
		one.Release()
		all.Release()
	})
}
