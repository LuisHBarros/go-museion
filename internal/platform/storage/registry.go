package storage

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"sync"
)

// The names of the storage backends. They are the values stored in the database.
const (
	BackendLocal = "local"
	BackendS3    = "s3"
)

// ErrUnknownBackend is returned for a backend name that is not configured.
var ErrUnknownBackend = errors.New("storage: backend not configured")

// Registry holds the configured backends by name and the active one, where new
// files go. Files already stored stay on the backend that holds them, so callers
// read and delete them through Get with the backend recorded for each file. It is
// safe for concurrent use; the backends can be changed while the server runs.
type Registry struct {
	mu       sync.RWMutex
	backends map[string]Storage
	active   string
	onError  ErrorObserver // may be nil

	keySeed  maphash.Seed
	keyLocks [256]chan struct{} // see LockKey; keys share them
}

// NewRegistry returns a Registry with local as the BackendLocal backend, active.
func NewRegistry(local Storage) *Registry {
	r := &Registry{
		backends: map[string]Storage{BackendLocal: local}, active: BackendLocal,
		keySeed: maphash.MakeSeed(),
	}
	for i := range r.keyLocks {
		r.keyLocks[i] = make(chan struct{}, 1)
	}
	return r
}

// LockKey waits until nobody else holds the lock of key, on any backend, and takes it. It returns
// the error of ctx if that ends first.
// Storing an object and recording who owns it are two steps, and so are recording that it
// moved and deleting the old one. Whoever does either holds the lock for both steps, so
// that one never deletes what the other has just stored. Call unlock once, and do not
// lock a second key before: two keys can share a lock.
//
// It only knows this process. Servers that share a database do not see each other's.
func (r *Registry) LockKey(ctx context.Context, key string) (unlock func(), err error) {
	lock := r.keyLocks[maphash.String(r.keySeed, key)%uint64(len(r.keyLocks))]
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// NewObservedRegistry is NewRegistry, with onError told of the errors of every backend.
func NewObservedRegistry(local Storage, onError ErrorObserver) *Registry {
	r := NewRegistry(nil)
	r.onError = onError
	r.backends[BackendLocal] = r.observe(BackendLocal, local)
	return r
}

func (r *Registry) observe(name string, s Storage) Storage {
	if r.onError == nil {
		return s
	}
	return &observed{Storage: s, backend: name, onError: r.onError}
}

// Get returns the backend with the name, or ErrUnknownBackend.
func (r *Registry) Get(name string) (Storage, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.backends[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownBackend, name)
	}
	return s, nil
}

// Active returns the name of the active backend and the backend itself.
func (r *Registry) Active() (string, Storage) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.active, r.backends[r.active]
}

// Set configures the backend with the name, replacing any previous one. A nil s
// removes it. The local backend and the active one cannot be removed.
func (r *Registry) Set(name string, s Storage) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s == nil {
		if name == BackendLocal || name == r.active {
			return fmt.Errorf("storage: cannot remove the %s backend, which is local or active", name)
		}
		delete(r.backends, name)
		return nil
	}
	r.backends[name] = r.observe(name, s)
	return nil
}

// SetActive makes the backend with the name the one new files go to. It returns
// ErrUnknownBackend if it is not configured.
func (r *Registry) SetActive(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.backends[name]; !ok {
		return fmt.Errorf("%w: %q", ErrUnknownBackend, name)
	}
	r.active = name
	return nil
}
