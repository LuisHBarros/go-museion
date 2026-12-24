package settings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"sync"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/storage"
)

// The states of a move.
const (
	MoveIdle      = "idle"
	MoveRunning   = "running"
	MoveDone      = "done" // all books were tried; Failed says how many are left
	MoveFailed    = "failed"
	MoveCancelled = "cancelled"
)

// moveBatch is how many books are read from the library at once.
const moveBatch = 100

// coverWidths are the widths of the cover files the ingest module makes for a
// book. The book records the largest one.
var coverWidths = []int{api.CoverSmallWidth, api.CoverLargeWidth}

// errBookGone means the book was deleted while its files were moved.
var errBookGone = errors.New("the book was deleted")

// MoveStatus is the progress of a move. Total is the number of books that had a
// file or cover elsewhere than on Target when it started; Moved and Failed count
// those done so far. A book deleted meanwhile counts in neither.
type MoveStatus struct {
	State      string     `json:"state"`
	Target     string     `json:"target,omitempty"`
	Total      int64      `json:"total"`
	Moved      int64      `json:"moved"`
	Failed     int64      `json:"failed"`
	LastError  string     `json:"last_error,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Mover moves the files and covers of every book to one backend, one move at a
// time, in the background. A file is copied, checked, recorded on the target, and
// only then deleted from where it was. A move that stops halfway, for whatever
// reason, leaves each book on one backend or the other; starting it again goes on
// where it stopped. It is safe for concurrent use.
type Mover struct {
	registry *storage.Registry
	catalog  api.Catalog
	log      *slog.Logger
	batch    int
	disk     *limit.Disk // of the local backend; nil has no limit

	mu      sync.Mutex
	status  MoveStatus
	cancel  chan struct{} // closed to cancel the running move; nil once closed
	done    chan struct{} // closed when the last move returns
	stopped bool
}

// NewMover returns a Mover that moves files between the backends of registry, and
// records where they are in catalog.
func NewMover(registry *storage.Registry, catalog api.Catalog, log *slog.Logger) *Mover {
	return &Mover{registry: registry, catalog: catalog, log: log, batch: moveBatch, status: MoveStatus{State: MoveIdle}}
}

// Status returns the progress of the running move, or of the last one.
func (m *Mover) Status() MoveStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// Running reports whether a move is running.
func (m *Mover) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status.State == MoveRunning
}

// Start starts moving the files to target in the background and returns at once.
// ctx is only used to count the books to move. It returns ErrMoveRunning if a move
// is running, ErrMoverStopped after Stop, and an error wrapping
// storage.ErrUnknownBackend if target is not configured.
//
// record runs once nothing else can stop the move from starting. If it fails, the move
// does not start. It must not call m.
func (m *Mover) Start(ctx context.Context, target string, record func() error) (MoveStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.stopped:
		return MoveStatus{}, ErrMoverStopped
	case m.status.State == MoveRunning:
		return MoveStatus{}, ErrMoveRunning
	}
	if _, err := m.registry.Get(target); err != nil {
		return MoveStatus{}, err
	}
	total, err := m.catalog.CountFilesToMove(ctx, target)
	if err != nil {
		return MoveStatus{}, fmt.Errorf("count files to move: %w", err)
	}
	if err := record(); err != nil {
		return MoveStatus{}, err
	}
	now := db.Now()
	m.status = MoveStatus{State: MoveRunning, Target: target, Total: total, StartedAt: &now}
	m.cancel, m.done = make(chan struct{}), make(chan struct{})
	// Not cancelled when the request that started the move ends.
	go m.run(context.WithoutCancel(ctx), target, m.cancel, m.done)
	m.log.Info("moving files", "target", target, "books", total)
	return m.status, nil
}

// Cancel stops the running move and returns its status once it has stopped, or
// ErrNoMove. record is as in Start: if it fails, the move goes on. It does not run for a
// move that is being cancelled already.
func (m *Mover) Cancel(record func() error) (MoveStatus, error) {
	m.mu.Lock()
	if m.status.State != MoveRunning {
		defer m.mu.Unlock()
		return m.status, ErrNoMove
	}
	if m.cancel != nil {
		if err := record(); err != nil {
			defer m.mu.Unlock()
			return m.status, err
		}
	}
	done := m.stopRunning()
	m.mu.Unlock()
	<-done
	return m.Status(), nil
}

// Stop cancels the running move, waits for it to stop and refuses new ones. It can
// be called more than once.
func (m *Mover) Stop() {
	m.mu.Lock()
	m.stopped = true
	done := m.stopRunning()
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

// stopRunning cancels the running move, if any, and returns the channel closed
// when the last move returns, or nil. m.mu must be held.
func (m *Mover) stopRunning() chan struct{} {
	if m.cancel != nil {
		close(m.cancel)
		m.cancel = nil
	}
	return m.done
}

func (m *Mover) run(parent context.Context, target string, cancel, done chan struct{}) {
	defer close(done)
	ctx, stop := context.WithCancel(parent)
	defer stop()
	go func() {
		select {
		case <-cancel:
			stop()
		case <-ctx.Done():
		}
	}()
	err := m.moveAll(ctx, target)
	m.finish(ctx, err)
}

// moveAll moves the books in batches, by id. A book that fails is left where it is
// and counted; the move goes on with the next one, unless the disk is full.
func (m *Mover) moveAll(ctx context.Context, target string) error {
	var after int64
	for {
		books, err := m.catalog.FilesToMove(ctx, target, after, m.batch)
		if err != nil {
			return fmt.Errorf("list files to move: %w", err)
		}
		if len(books) == 0 {
			return nil
		}
		for _, b := range books {
			err := m.moveBook(ctx, target, b)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			m.record(ctx, b.BookID, err)
			// The other books would not fit either, and each would be downloaded to find out.
			if errors.Is(err, limit.ErrDiskFull) {
				return err
			}
		}
		after = books[len(books)-1].BookID
	}
}

func (m *Mover) record(ctx context.Context, bookID int64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case err == nil:
		m.status.Moved++
	case errors.Is(err, errBookGone):
	default:
		m.status.Failed++
		m.status.LastError = fmt.Sprintf("book %d: %v", bookID, err)
		m.log.WarnContext(ctx, "could not move the files of a book", "book_id", bookID, "err", err)
	}
}

func (m *Mover) finish(ctx context.Context, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := db.Now()
	m.status.FinishedAt = &now
	switch {
	case ctx.Err() != nil:
		m.status.State = MoveCancelled
	case err != nil:
		m.status.State = MoveFailed
		m.status.LastError = err.Error()
	default:
		m.status.State = MoveDone
	}
	m.log.Info("stopped moving files", "state", m.status.State, "target", m.status.Target,
		"moved", m.status.Moved, "failed", m.status.Failed, "err", err)
}

// moveBook moves the file and the covers of the book that are not on target.
func (m *Mover) moveBook(ctx context.Context, target string, b api.StoredFiles) error {
	var errs []error
	if b.StorageBackend != target {
		err := m.moveObjects(ctx, b.StorageBackend, target,
			[]object{{key: b.StorageKey, required: true, verifyHash: true, shared: true}},
			func() error { return m.catalog.MoveFile(ctx, b, target) })
		if errors.Is(err, errBookGone) {
			return err
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("file: %w", err))
		}
	}
	if b.CoverKey != "" && b.CoverBackend != target {
		err := m.moveObjects(ctx, b.CoverBackend, target, coverObjects(b.CoverKey),
			func() error { return m.catalog.MoveCover(ctx, b, target) })
		if errors.Is(err, errBookGone) {
			return err
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("cover: %w", err))
		}
	}
	return errors.Join(errs...)
}

// object is a stored object to move. One that is not required, such as a smaller
// cover, may be missing. One that is shared can get a new owner under the same key:
// the key of a book's file comes from its content, so importing the file again after
// its book was deleted gives it to another book.
type object struct {
	key        string
	required   bool
	verifyHash bool
	shared     bool
}

// coverObjects returns the cover files of a book that records coverKey: that one and,
// if the ingest module made it, the other widths next to it.
func coverObjects(coverKey string) []object {
	objects := []object{{key: coverKey, required: true}}
	if coverKey != api.CoverKeyNextTo(coverKey, api.CoverLargeWidth) {
		return objects
	}
	for _, w := range coverWidths {
		if key := api.CoverKeyNextTo(coverKey, w); key != coverKey {
			objects = append(objects, object{key: key})
		}
	}
	return objects
}

// moveObjects copies the objects from source to target, records them on target with
// record, and then deletes them from source. If the book changed since it was read,
// record changes nothing and both copies stay, as either may be in use. The first object
// is the one the book records.
func (m *Mover) moveObjects(ctx context.Context, source, target string, objects []object, record func() error) error {
	src, err := m.registry.Get(source)
	if err != nil {
		return err
	}
	dst, err := m.registry.Get(target)
	if err != nil {
		return err
	}
	var copied, notShared []string
	for _, o := range objects {
		found, err := copyObject(ctx, src, dst, o, m.room(target))
		if err != nil {
			return err
		}
		if found {
			copied = append(copied, o.key)
			if !o.shared {
				notShared = append(notShared, o.key)
			}
		}
	}
	// Once the move is recorded, the book can be deleted and its file imported again
	// on source, under the same key. That import waits until the old copy is deleted.
	unlock, err := m.registry.LockKey(ctx, objects[0].key)
	if err != nil {
		return err
	}
	defer unlock()
	err = record()
	switch {
	case errors.Is(err, api.ErrNotFound):
		// A shared copy stays: it can be the file of a book imported just now.
		m.deleteAll(ctx, dst, target, notShared)
		return errBookGone
	case errors.Is(err, api.ErrChanged):
		return fmt.Errorf("changed while it was moved; the copies on %s and %s are both kept", source, target)
	case err != nil:
		return fmt.Errorf("record the move: %w", err)
	}
	m.deleteAll(ctx, src, source, copied)
	return nil
}

// room returns the disk that a copy to target takes space on, or nil if it is not ours.
func (m *Mover) room(target string) *limit.Disk {
	if target == storage.BackendLocal {
		return m.disk
	}
	return nil
}

// deleteAll deletes the keys from s. No book points to them there, so a
// failure only leaves a file behind, which is logged.
func (m *Mover) deleteAll(ctx context.Context, s storage.Storage, backend string, keys []string) {
	for _, key := range keys {
		if err := s.Delete(ctx, key); err != nil {
			m.log.WarnContext(ctx, "could not delete a moved file", "backend", backend, "key", key, "err", err)
		}
	}
}

// copyObject copies o from src to dst and checks the copy has the same size and,
// if o.verifyHash, the same SHA-256. It reports whether o was found on src. If it
// is not there but already on dst, it returns false and no error; if it is on
// neither and required, an error.
func copyObject(ctx context.Context, src, dst storage.Storage, o object, room *limit.Disk) (bool, error) {
	r, info, err := src.Open(ctx, o.key)
	if errors.Is(err, storage.ErrNotFound) {
		return false, checkMissing(ctx, dst, o)
	}
	if err != nil {
		return false, fmt.Errorf("open %q: %w", o.key, err)
	}
	defer func() { _ = r.Close() }()
	release, err := room.Reserve(info.Size)
	if err != nil {
		return false, fmt.Errorf("copy %q: %w", o.key, err)
	}
	defer release()
	var sum hash.Hash
	var body io.Reader = r
	if o.verifyHash {
		sum = sha256.New()
		body = io.TeeReader(r, sum)
	}
	if err := dst.Put(ctx, o.key, body, info.Size); err != nil {
		return false, fmt.Errorf("copy %q: %w", o.key, err)
	}
	if err := verifyCopy(ctx, dst, o.key, info.Size, sum); err != nil {
		return false, err
	}
	return true, nil
}

// checkMissing returns an error if o, missing from the source, is required and is
// not on dst either.
func checkMissing(ctx context.Context, dst storage.Storage, o object) error {
	if !o.required {
		return nil
	}
	ok, err := dst.Exists(ctx, o.key)
	if err != nil {
		return fmt.Errorf("look for %q: %w", o.key, err)
	}
	if !ok {
		return fmt.Errorf("%q is on neither backend", o.key)
	}
	return nil
}

// verifyCopy checks that the object at key in s has size bytes and, if sum is not
// nil, the same SHA-256.
func verifyCopy(ctx context.Context, s storage.Storage, key string, size int64, sum hash.Hash) error {
	r, info, err := s.Open(ctx, key)
	if err != nil {
		return fmt.Errorf("verify %q: %w", key, err)
	}
	defer func() { _ = r.Close() }()
	if info.Size != size {
		return fmt.Errorf("verify %q: the copy has %d bytes, not %d", key, info.Size, size)
	}
	if sum == nil {
		return nil
	}
	got := sha256.New()
	if _, err := io.Copy(got, r); err != nil {
		return fmt.Errorf("verify %q: %w", key, err)
	}
	if !bytes.Equal(got.Sum(nil), sum.Sum(nil)) {
		return fmt.Errorf("verify %q: the copy has another SHA-256", key)
	}
	return nil
}
