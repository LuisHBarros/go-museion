package limit

import (
	"context"
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"
)

func TestLimiter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := New(1, 5*time.Second)
		release, err := l.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := l.Acquire(t.Context()); !errors.Is(err, ErrBusy) || time.Since(start) != 5*time.Second {
			t.Errorf("full: %v after %v, want ErrBusy after 5s", err, time.Since(start))
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := l.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("client gone: %v, want the error of its context", err)
		}
		time.AfterFunc(time.Second, release)
		release, err = l.Acquire(t.Context())
		if err != nil {
			t.Errorf("a slot got free in time: %v", err)
		}
		release()
	})
}

func TestLimiterWithoutWait(t *testing.T) {
	l := New(1, 0)
	release, err := l.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Acquire(t.Context()); !errors.Is(err, ErrBusy) {
		t.Errorf("full: %v, want ErrBusy", err)
	}
	release()
	if _, err := l.Acquire(t.Context()); err != nil {
		t.Errorf("after the release: %v", err)
	}
}

func TestNilLimitsNothing(t *testing.T) {
	release, err := (*Limiter)(nil).Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	release()
	if release, err = (*Disk)(nil).Reserve(math.MaxInt64); err != nil {
		t.Fatal(err)
	}
	release()
}

func TestDiskReserve(t *testing.T) {
	d := NewDisk("", 100)
	d.free = func(string) (int64, bool, error) { return 1000, true, nil }
	release, err := d.Reserve(500)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Reserve(401); !errors.Is(err, ErrDiskFull) {
		t.Errorf("901 of 900 bytes: %v, want ErrDiskFull", err)
	}
	other, err := d.Reserve(400)
	if err != nil {
		t.Errorf("900 of 900 bytes: %v", err)
	}
	other()
	release()
	if _, err := d.Reserve(900); err != nil {
		t.Errorf("after the releases: %v", err)
	}

	d.free = func(string) (int64, bool, error) { return 0, false, nil }
	if _, err := d.Reserve(math.MaxInt32); err != nil {
		t.Errorf("unknown free space: %v, want no limit", err)
	}
	d.free = func(string) (int64, bool, error) { return 0, false, errors.New("no such disk") }
	if _, err := d.Reserve(1); err == nil || errors.Is(err, ErrDiskFull) {
		t.Errorf("unreadable disk: %v, want the cause", err)
	}
}

func TestDiskOfThisHost(t *testing.T) {
	release, err := NewDisk(t.TempDir(), 0).Reserve(1)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, known, _ := freeSpace(t.TempDir()); !known {
		t.Skip("this system does not tell its free space")
	}
	if _, err := NewDisk(t.TempDir(), math.MaxInt64/2).Reserve(1); !errors.Is(err, ErrDiskFull) {
		t.Errorf("a minimum no disk has: %v, want ErrDiskFull", err)
	}
	if _, err := NewDisk("/no/such/folder", 0).Reserve(1); err == nil {
		t.Error("missing folder: no error")
	}
}
