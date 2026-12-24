package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
)

func TestRegistry(t *testing.T) {
	local, other := newLocalForRegistry(t), newLocalForRegistry(t)
	r := NewRegistry(local)

	if name, s := r.Active(); name != BackendLocal || s != local {
		t.Fatalf("Active() = %q, %v; want local", name, s)
	}
	if _, err := r.Get(BackendS3); !errors.Is(err, ErrUnknownBackend) {
		t.Fatalf("Get(s3) error = %v, want ErrUnknownBackend", err)
	}
	if err := r.SetActive(BackendS3); !errors.Is(err, ErrUnknownBackend) {
		t.Fatalf("SetActive(s3) error = %v, want ErrUnknownBackend", err)
	}

	if err := r.Set(BackendS3, other); err != nil {
		t.Fatal(err)
	}
	if err := r.SetActive(BackendS3); err != nil {
		t.Fatal(err)
	}
	if name, s := r.Active(); name != BackendS3 || s != other {
		t.Fatalf("Active() = %q, %v; want s3", name, s)
	}
	if s, err := r.Get(BackendLocal); err != nil || s != local {
		t.Fatalf("Get(local) = %v, %v; want local", s, err)
	}

	if err := r.Set(BackendS3, nil); err == nil {
		t.Fatal("removed the active backend")
	}
	if err := r.Set(BackendLocal, nil); err == nil {
		t.Fatal("removed the local backend")
	}
	if err := r.SetActive(BackendLocal); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(BackendS3, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(BackendS3); !errors.Is(err, ErrUnknownBackend) {
		t.Fatalf("Get(s3) after removal error = %v, want ErrUnknownBackend", err)
	}
}

func TestRegistryConcurrent(t *testing.T) {
	r := NewRegistry(newLocalForRegistry(t))
	other := newLocalForRegistry(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				_ = r.Set(BackendS3, other)
				_ = r.SetActive(BackendS3)
				_, _ = r.Get(BackendS3)
				r.Active()
				_ = r.SetActive(BackendLocal)
			}
		})
	}
	wg.Wait()
}

func newLocalForRegistry(t *testing.T) *Local {
	t.Helper()
	l, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRegistryLockKey(t *testing.T) {
	r := NewRegistry(newLocalForRegistry(t))
	var wg sync.WaitGroup
	n := 0 // the race detector complains if the lock does not guard it
	for range 8 {
		wg.Go(func() {
			for range 100 {
				unlock, err := r.LockKey(t.Context(), "books/a.epub")
				if err != nil {
					t.Error(err)
					return
				}
				n++
				unlock()
			}
		})
	}
	wg.Wait()
	if n != 800 {
		t.Errorf("n = %d, want 800", n)
	}
	for range 1000 { // released: no key waits for one locked before
		unlock, err := r.LockKey(t.Context(), rand.Text())
		if err != nil {
			t.Fatal(err)
		}
		unlock()
	}
	unlock, err := r.LockKey(t.Context(), "books/a.epub")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.LockKey(ctx, "books/a.epub"); !errors.Is(err, context.Canceled) {
		t.Errorf("LockKey of a held key = %v, want the error of its context", err)
	}
}
