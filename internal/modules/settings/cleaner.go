package settings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/storage"
)

const (
	// orphanAge is how old a file without a book must be. An import stores the file
	// before it creates the book, so a new one may just be waiting for it.
	orphanAge = 24 * time.Hour
	// A cleanup that is not forced stops if it would delete more than this many files
	// and more than this part of a backend: the database is then likely the wrong one.
	maxOrphans       = 50
	maxOrphanPercent = 20

	cleanupBatch = 100
	// cleanupCheckEvery is how often RunCleanups reads the interval, which applies
	// within this time after a change.
	cleanupCheckEvery = time.Minute
)

// cleanupPrefixes are the folders of the files that the server names itself. Nothing
// else on a backend is ever looked at.
var cleanupPrefixes = []string{api.BookKeyPrefix, api.CoverKeyPrefix}

// CleanupStatus is the progress of a cleanup. Orphans are the files without a book, with
// OrphanBytes in all; in a dry run they stay. Failed counts those that could not be
// deleted. An orphan that got a book meanwhile counts in neither Deleted nor Failed.
type CleanupStatus struct {
	State       string     `json:"state"` // as in MoveStatus
	DryRun      bool       `json:"dry_run"`
	Scanned     int64      `json:"scanned"`
	Orphans     int64      `json:"orphans"`
	OrphanBytes int64      `json:"orphan_bytes"`
	Deleted     int64      `json:"deleted"`
	Failed      int64      `json:"failed"`
	LastError   string     `json:"last_error,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

// CleanupOptions are the choices of one cleanup. DryRun only counts. Force deletes also
// when there are suspiciously many orphans.
type CleanupOptions struct {
	DryRun bool
	Force  bool
}

// Cleaner deletes the files that no book uses, which crashes, failed deletes and
// interrupted moves leave behind. It runs one cleanup at a time, in the background, and
// must not run together with a Mover: a file being moved has a copy that no book records.
// It is safe for concurrent use.
type Cleaner struct {
	registry *storage.Registry
	catalog  api.Catalog
	log      *slog.Logger
	now      func() time.Time // tests replace it

	mu      sync.Mutex
	status  CleanupStatus
	cancel  context.CancelFunc // of the last cleanup; nil before the first
	done    chan struct{}      // closed when the last cleanup returns
	stopped bool
}

// NewCleaner returns a Cleaner of the backends of registry. catalog tells which files
// have a book.
func NewCleaner(registry *storage.Registry, catalog api.Catalog, log *slog.Logger) *Cleaner {
	return &Cleaner{registry: registry, catalog: catalog, log: log, now: time.Now, status: CleanupStatus{State: MoveIdle}}
}

// Status returns the progress of the running cleanup, or of the last one.
func (c *Cleaner) Status() CleanupStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

// Running reports whether a cleanup is running.
func (c *Cleaner) Running() bool { return c.Status().State == MoveRunning }

// Start starts a cleanup in the background and returns at once. It returns
// ErrCleanupRunning if one is running, and ErrMoverStopped after Stop. record runs once
// nothing else can stop the cleanup from starting. If it fails, the cleanup does not start.
// It must not call c.
func (c *Cleaner) Start(ctx context.Context, opts CleanupOptions, record func() error) (CleanupStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.stopped:
		return CleanupStatus{}, ErrMoverStopped
	case c.status.State == MoveRunning:
		return CleanupStatus{}, ErrCleanupRunning
	}
	if err := record(); err != nil {
		return CleanupStatus{}, err
	}
	now := c.now().UTC()
	c.status = CleanupStatus{State: MoveRunning, DryRun: opts.DryRun, StartedAt: &now}
	// Not cancelled when the request that started the cleanup ends.
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx)) //nolint:gocritic // run calls cancel
	done := make(chan struct{})
	c.cancel, c.done = cancel, done
	go func() {
		defer close(done)
		defer cancel()
		c.finish(ctx, c.run(ctx, opts))
	}()
	return c.status, nil
}

// Stop cancels the running cleanup, waits for it to stop and refuses new ones. It can be
// called more than once.
func (c *Cleaner) Stop() {
	c.mu.Lock()
	c.stopped = true
	cancel, done := c.cancel, c.done
	c.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// update changes the status.
func (c *Cleaner) update(change func(*CleanupStatus)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change(&c.status)
}

func (c *Cleaner) finish(ctx context.Context, err error) {
	now := c.now().UTC()
	c.update(func(s *CleanupStatus) {
		s.FinishedAt = &now
		switch {
		case ctx.Err() != nil:
			s.State = MoveCancelled
		case err != nil:
			s.State = MoveFailed
			s.LastError = err.Error()
		default:
			s.State = MoveDone
		}
	})
	s := c.Status()
	c.log.Info("stopped cleaning up files", "state", s.State, "dry_run", s.DryRun, "scanned", s.Scanned,
		"orphans", s.Orphans, "deleted", s.Deleted, "failed", s.Failed, "err", err)
}

// orphans are the files without a book on one backend.
type orphans struct {
	backend string
	store   storage.Storage
	keys    []string
	used    bool // a book has at least one of the files looked up
}

// run looks for the orphans of every backend first, and deletes only if none of them has
// too many.
func (c *Cleaner) run(ctx context.Context, opts CleanupOptions) error {
	var found []orphans
	for _, backend := range []string{storage.BackendLocal, storage.BackendS3} {
		store, err := c.registry.Get(backend)
		if errors.Is(err, storage.ErrUnknownBackend) {
			continue
		}
		if err != nil {
			return err
		}
		o, scanned, err := c.find(ctx, backend, store)
		if err != nil {
			return fmt.Errorf("look for files without a book on %s: %w", backend, err)
		}
		if !opts.DryRun && !opts.Force && suspicious(o, scanned) {
			n := len(o.keys)
			return fmt.Errorf("%d of the %d files on %s have no book, which is suspiciously many: "+
				"check that this is the right database, and use force if it is", n, scanned, backend)
		}
		found = append(found, o)
	}
	if opts.DryRun {
		return nil
	}
	for _, o := range found {
		if err := c.deleteAll(ctx, o); err != nil {
			return err
		}
	}
	return nil
}

// suspicious reports whether so many of the scanned files have no book that the database
// may be the wrong one: a large part of them, and either many or no file with a book.
// The second catches a small library on an empty database.
func suspicious(o orphans, scanned int64) bool {
	n := int64(len(o.keys))
	return n*100 > scanned*maxOrphanPercent && (n > maxOrphans || !o.used)
}

// find returns the orphans of a backend and how many files it looked at.
func (c *Cleaner) find(ctx context.Context, backend string, store storage.Storage) (found orphans, scanned int64, err error) {
	found = orphans{backend: backend, store: store}
	sizes := make(map[string]int64, cleanupBatch) // of the old files to look up next
	for _, prefix := range cleanupPrefixes {
		err := store.List(ctx, prefix, func(key string, info storage.ObjectInfo) error {
			scanned++
			c.update(func(s *CleanupStatus) { s.Scanned++ })
			if c.old(info) {
				sizes[key] = info.Size
			}
			if len(sizes) < cleanupBatch {
				return nil
			}
			return c.addUnused(ctx, &found, sizes)
		})
		if err != nil {
			return orphans{}, 0, err
		}
	}
	return found, scanned, c.addUnused(ctx, &found, sizes)
}

// addUnused adds the files that no book uses to found, and empties sizes, which has the
// size of each file by its key.
func (c *Cleaner) addUnused(ctx context.Context, found *orphans, sizes map[string]int64) error {
	used, err := c.catalog.KeysInUse(ctx, found.backend, slices.Collect(maps.Keys(sizes)))
	if err != nil {
		return err
	}
	for key, size := range sizes {
		if used[key] {
			found.used = true
		} else {
			found.keys = append(found.keys, key)
			c.update(func(s *CleanupStatus) { s.Orphans++; s.OrphanBytes += size })
		}
	}
	clear(sizes)
	return nil
}

func (c *Cleaner) old(info storage.ObjectInfo) bool { return c.now().Sub(info.ModTime) > orphanAge }

// deleteAll deletes the orphans. It only fails if ctx is done.
func (c *Cleaner) deleteAll(ctx context.Context, o orphans) error {
	for _, key := range o.keys {
		deleted, err := c.deleteOrphan(ctx, o, key)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.update(func(s *CleanupStatus) {
			switch {
			case err != nil:
				s.Failed++
				s.LastError = err.Error()
			case deleted:
				s.Deleted++
			}
		})
		if err != nil {
			c.log.WarnContext(ctx, "could not delete a file without a book", "backend", o.backend, "key", key, "err", err)
		}
	}
	return nil
}

// deleteOrphan deletes the file at key if it still is an orphan. The lock keeps an import
// of the same file from storing it, or creating its book, between the check and the delete.
func (c *Cleaner) deleteOrphan(ctx context.Context, o orphans, key string) (deleted bool, err error) {
	unlock, err := c.registry.LockKey(ctx, key)
	if err != nil {
		return false, err
	}
	defer unlock()
	f, info, err := o.store.Open(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	if !c.old(info) {
		return false, nil
	}
	used, err := c.catalog.KeysInUse(ctx, o.backend, []string{key})
	if err != nil || used[key] {
		return false, err
	}
	if err := o.store.Delete(ctx, key); err != nil {
		return false, err
	}
	return true, nil
}
