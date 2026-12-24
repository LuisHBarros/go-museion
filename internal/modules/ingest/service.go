// Package ingest turns files into books: it checks a file, reads its metadata,
// stores it and has the library create the book.
package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"go-museion/internal/modules/ingest/metadata"
	"go-museion/internal/modules/library/api"
	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/storage"
)

const (
	tempPattern = "ingest-*"
	headBytes   = 512 // enough for detect
)

// Covers makes the cover of a book from an image, in the background. bookUID is the uid
// the book got when it was imported. Enqueue returns false if it cannot take the image.
// CoverQueue implements it.
type Covers interface {
	Enqueue(ctx context.Context, bookID int64, bookUID string, image []byte) bool
}

// Stores gives the storage backends: the active one, where new files go, and the
// others by name, which hold files stored before the active one changed. LockKey keeps
// others, such as a move between backends, away from a key until unlock is called.
// *storage.Registry implements it.
type Stores interface {
	Active() (name string, store storage.Storage)
	Get(name string) (storage.Storage, error)
	LockKey(key string) (unlock func())
}

// Options configure a Service. TempDir holds each file while it is checked; no
// other Service may use it at the same time.
//
// OnImport and OnScan, if set, are told of each file that was uploaded or scanned, with
// one of the sources and results below, and of each scan that ran to its end.
type Options struct {
	TempDir  string
	OnImport func(source, result string)
	OnScan   func()
}

// Where a file came from, for OnImport.
const (
	sourceUpload = "upload"
	sourceScan   = "scan"
)

// imported tells OnImport what happened to a file. The result is added, duplicate,
// too_large, unsupported or failed.
func (s *Service) imported(source string, err error) {
	if s.opts.OnImport == nil {
		return
	}
	result := "failed"
	_, duplicate := errors.AsType[*DuplicateError](err)
	switch {
	case err == nil:
		result = "added"
	case duplicate:
		result = "duplicate"
	case errors.Is(err, ErrTooLarge):
		result = "too_large"
	case errors.Is(err, ErrUnsupportedFormat):
		result = "unsupported"
	}
	s.opts.OnImport(source, result)
}

// Service runs the ingest pipeline. It can be shared between goroutines.
type Service struct {
	stores  Stores
	catalog api.Catalog
	covers  Covers
	opts    Options
	server  settingsapi.Options // the upload cap and the scan interval
	log     *slog.Logger
	parsers map[string]metadata.Parser // by format
	// locks are held while a file is looked up, stored and imported, picked by
	// the first byte of its hash. Without them, a failed import could delete the
	// file that a concurrent one of the same book has just stored.
	locks [256]sync.Mutex
}

// NewService returns a Service, which stores each file on the backend active when
// it is imported. It reads the maximum size of a file from server on each import,
// so a change applies to the next one. It creates opts.TempDir if needed, and
// removes the files a crash may have left there.
func NewService(stores Stores, catalog api.Catalog, covers Covers, server settingsapi.Options, opts Options, log *slog.Logger) (*Service, error) {
	if err := os.MkdirAll(opts.TempDir, 0o750); err != nil {
		return nil, fmt.Errorf("ingest: create temp dir: %w", err)
	}
	stale, err := filepath.Glob(filepath.Join(opts.TempDir, tempPattern))
	if err != nil {
		return nil, fmt.Errorf("ingest: list temp files: %w", err)
	}
	for _, path := range stale {
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("ingest: remove old temp file: %w", err)
		}
	}
	return &Service{
		stores: stores, catalog: catalog, covers: covers, opts: opts, server: server, log: log,
		parsers: map[string]metadata.Parser{
			"epub": metadata.EPUB{},
			"pdf":  metadata.PDF{},
			"cbz":  metadata.CBZ{},
			"cbr":  metadata.CBR{},
		},
	}, nil
}

// Source is a file to ingest. Name is its file name, without a folder. Size may
// be 0 if it is not known; it is only used to refuse a large file early.
type Source struct {
	Name   string
	Reader io.Reader
	Size   int64
}

// Ingest stores the file and creates its book, with these genres. It returns
// ErrTooLarge, ErrUnsupportedFormat, a *DuplicateError if the library has the
// file already, or an *api.InputError for an unknown genre. Metadata that cannot
// be read is not an error: the book is then named after the file.
func (s *Service) Ingest(ctx context.Context, src Source, genreIDs []int64) (bookID int64, err error) {
	maxBytes := s.maxBytes() // once, so the whole file is held to the same cap
	if src.Size > maxBytes {
		return 0, ErrTooLarge
	}
	tmp, err := os.CreateTemp(s.opts.TempDir, tempPattern)
	if err != nil {
		return 0, fmt.Errorf("ingest: create temp file: %w", err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	f, err := s.receive(ctx, tmp, src, maxBytes)
	if err != nil {
		return 0, err
	}

	added, err := s.add(ctx, f, genreIDs)
	if err != nil {
		return 0, err
	}
	if len(added.image) > 0 {
		// Without the cancellation of ctx: the book exists now, so a later scan
		// would skip the file and never make up for a lost cover. Enqueue limits
		// its wait, and logs a failure itself.
		s.covers.Enqueue(context.WithoutCancel(ctx), added.bookID, added.bookUID, added.image)
	}
	return added.bookID, nil
}

// maxBytes is the maximum size of a file now.
func (s *Service) maxBytes() int64 { return s.server.Current().UploadMaxBytes }

// received is a file copied to the temp folder.
type received struct {
	file   *os.File
	name   string
	size   int64
	sum    [sha256.Size]byte
	format string
}

func (f *received) sha256() string { return hex.EncodeToString(f.sum[:]) }

// key is where the file is stored, such as books/ab/cd/abcd....epub.
func (f *received) key() string {
	sum := f.sha256()
	return api.BookKeyPrefix + sum[:2] + "/" + sum[2:4] + "/" + sum + "." + f.format
}

// receive copies src to tmp, hashing it on the way, and detects its format. It
// returns ErrTooLarge if src has more than maxBytes.
func (s *Service) receive(ctx context.Context, tmp *os.File, src Source, maxBytes int64) (*received, error) {
	in := &sourceReader{cancelled: ctx.Err, r: src.Reader}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(in, maxBytes+1))
	if in.err != nil {
		return nil, fmt.Errorf("%w: %w", errReadSource, in.err)
	}
	if err != nil {
		return nil, fmt.Errorf("ingest: write temp file: %w", err)
	}
	if size > maxBytes {
		return nil, ErrTooLarge
	}
	head := make([]byte, min(size, headBytes))
	if _, err := tmp.ReadAt(head, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("ingest: read temp file: %w", err)
	}
	format, ok := detect(head, src.Name)
	if !ok {
		return nil, ErrUnsupportedFormat
	}
	return &received{file: tmp, name: src.Name, size: size, sum: [sha256.Size]byte(hash.Sum(nil)), format: format}, nil
}

// add creates the book of f unless the library has it, and returns the job for its
// cover, without an image if the file has none.
func (s *Service) add(ctx context.Context, f *received, genreIDs []int64) (coverJob, error) {
	lock := &s.locks[f.sum[0]]
	lock.Lock()
	defer lock.Unlock()

	if err := s.checkNew(ctx, f.sha256()); err != nil {
		return coverJob{}, err
	}
	meta := s.parse(ctx, f)
	d := buildDraft(meta, f.name)
	d.Format = f.format
	d.StorageKey = f.key()
	d.SHA256 = f.sha256()
	d.SizeBytes = f.size
	d.GenreIDs = genreIDs
	bookID, bookUID, err := s.storeAndImport(ctx, f, d)
	return coverJob{bookID: bookID, bookUID: bookUID, image: meta.Cover}, err
}

// checkNew returns a *DuplicateError if there is a book with this hash.
func (s *Service) checkNew(ctx context.Context, sum string) error {
	id, found, err := s.catalog.BookIDBySHA256(ctx, sum)
	if err != nil {
		return fmt.Errorf("ingest: look up hash: %w", err)
	}
	if found {
		return &DuplicateError{BookID: id}
	}
	return nil
}

// parse reads the metadata of f, or returns an empty one if that fails.
func (s *Service) parse(ctx context.Context, f *received) (meta *metadata.Metadata) {
	fail := func(cause any) {
		s.log.WarnContext(ctx, "could not read the metadata of a book", "file", f.name, "format", f.format, "err", cause)
		meta = &metadata.Metadata{}
	}
	// The parsers work on untrusted files, one of them through a large
	// library: a panic must not stop the server.
	defer func() {
		if p := recover(); p != nil {
			fail(p)
		}
	}()
	meta, err := s.parsers[f.format].Parse(ctx, f.file, f.size)
	if err != nil {
		fail(err)
	}
	return meta
}

// storeAndImport stores the file first: a file without a book is harmless, a
// book without its file is not. It uses the backend active when it starts for
// the whole import, so a failed one is cleaned up where its file went even if
// the active backend changes meanwhile. A file already on that backend under
// the key may be another book's, so it is never deleted. Files on the other
// backends are not touched. It holds the lock of the key, or a move of a deleted book
// with the same file could delete what is stored here before the new book has it.
func (s *Service) storeAndImport(ctx context.Context, f *received, d api.BookDraft) (bookID int64, bookUID string, err error) {
	unlock := s.stores.LockKey(d.StorageKey)
	defer unlock()

	backend, store := s.stores.Active()
	d.StorageBackend = backend
	existed, err := store.Exists(ctx, d.StorageKey)
	if err != nil {
		return 0, "", fmt.Errorf("ingest: look up file: %w", err)
	}
	if err := store.Put(ctx, d.StorageKey, io.NewSectionReader(f.file, 0, f.size), f.size); err != nil {
		return 0, "", fmt.Errorf("ingest: store file: %w", err)
	}
	bookID, bookUID, err = s.catalog.ImportBook(ctx, d)
	if err == nil {
		return bookID, bookUID, nil
	}

	// The request may be what was cancelled, so clean up without its context.
	ctx = context.WithoutCancel(ctx)
	newErr := s.checkNew(ctx, d.SHA256)
	if _, duplicate := errors.AsType[*DuplicateError](newErr); duplicate && errors.Is(err, api.ErrExists) {
		return 0, "", newErr // another process was faster
	}
	// Any doubt about whether a book uses the file means it stays.
	if !existed && newErr == nil && !errors.Is(err, api.ErrExists) {
		if delErr := store.Delete(ctx, d.StorageKey); delErr != nil {
			s.log.ErrorContext(ctx, "could not remove the file of a failed import", "backend", backend, "key", d.StorageKey, "err", delErr)
		}
	}
	return 0, "", fmt.Errorf("ingest: import book: %w", err)
}

// sourceReader reads r until cancelled, the Err method of a context, returns an
// error. It remembers the error, so that a failed copy can be blamed on the right
// side.
type sourceReader struct {
	cancelled func() error
	r         io.Reader
	err       error
}

func (s *sourceReader) Read(p []byte) (int, error) {
	if s.err = s.cancelled(); s.err != nil {
		return 0, s.err
	}
	n, err := s.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}
