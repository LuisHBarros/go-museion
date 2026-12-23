package storage

import (
	"errors"
	"fmt"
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
}

// NewRegistry returns a Registry with local as the BackendLocal backend, active.
func NewRegistry(local Storage) *Registry {
	return &Registry{backends: map[string]Storage{BackendLocal: local}, active: BackendLocal}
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
