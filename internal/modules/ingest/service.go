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

	"go-museion/internal/modules/ingest/metadata"
	"go-museion/internal/modules/library/api"
	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/storage"
)

const (
	tempPattern = "ingest-*"
	headBytes   = 512 // enough for detect
)

// Covers makes the covers of new books in the background. Wake tells it that the catalog
// has a new cover job. *CoverWorker implements it.
type Covers interface {
	Wake()
}

// Stores gives the storage backends: the active one, where new files go, and the
// others by name, which hold files stored before the active one changed. LockKey keeps
// others, such as a move between backends or a delete, away from a key until unlock is called.
// *storage.Registry implements it.
type Stores interface {
	Active() (name string, store storage.Storage)
	Get(name string) (storage.Storage, error)
	LockKey(ctx context.Context, key string) (unlock func(), err error)
}

// Options configure a Service. TempDir holds each file while it is checked; no
// other Service may use it at the same time. The limits keep the server within its
// means; their zero values set none.
//
// OnImport and OnScan, if set, are told of each file that was uploaded or scanned, with
// one of the sources and results below, and of each scan that ran to its end.
type Options struct {
	TempDir string
	// Uploads is how many upload requests can run at once.
	Uploads *limit.Limiter
	// Disk keeps space free where TempDir and the local backend are.
	Disk *limit.Disk
	// MaxLibraryBytes is the maximum size of all books together.
	MaxLibraryBytes int64

	OnImport func(source, result string)
	OnScan   func()
}

// Where a file came from, for OnImport.
const (
	sourceUpload = "upload"
	sourceScan   = "scan"
)

// imported tells OnImport what happened to a file. The result is added, duplicate,
// too_large, unsupported, no_room (the disk or the library is full) or failed.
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
	case noRoom(err):
		result = "no_room"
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
}

// parsers are the readers of metadata by format.
var parsers = map[string]metadata.Parser{
	"epub": metadata.EPUB{},
	"pdf":  metadata.PDF{},
	"cbz":  metadata.CBZ{},
	"cbr":  metadata.CBR{},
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
	}, nil
}

// Source is a file to ingest. Name is its file name, without a folder. Size may
// be 0 if it is not known; it is only used to refuse a large file early. AtMost is then
// the most it can be, or 0 if that is not known either.
type Source struct {
	Name   string
	Reader io.Reader
	Size   int64
	AtMost int64
}

// maxSize returns the most bytes that src can have, given the maximum size of a file.
func (src Source) maxSize(maxBytes int64) int64 {
	if src.Size > 0 {
		return src.Size
	}
	if src.AtMost > 0 {
		return min(src.AtMost, maxBytes)
	}
	return maxBytes
}

// Ingest stores the file and creates its book, with these genres. It returns
// ErrTooLarge, ErrUnsupportedFormat, a *DuplicateError if the library has the
// file already, limit.ErrDiskFull or ErrLibraryFull if there is no room for it, or an
// *api.InputError for an unknown genre. Metadata that cannot
// be read is not an error: the book is then named after the file.
func (s *Service) Ingest(ctx context.Context, src Source, genreIDs []int64) (bookID int64, err error) {
	maxBytes := s.maxBytes() // once, so the whole file is held to the same cap
	if src.Size > maxBytes {
		return 0, ErrTooLarge
	}
	needed := src.maxSize(maxBytes)
	if backend, _ := s.stores.Active(); backend == api.BackendLocal {
		needed *= 2 // the temporary file and the stored one, until the first is gone
	}
	release, err := s.opts.Disk.Reserve(needed)
	if err != nil {
		return 0, err
	}
	defer release()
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

	return s.add(ctx, f, genreIDs)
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

// add creates the book of f unless the library has it. It holds the lock of the storage key
// all along. Without it, a failed import could delete the file that a concurrent one of the
// same book has just stored, and so could a move or a delete of an older book with it.
func (s *Service) add(ctx context.Context, f *received, genreIDs []int64) (bookID int64, err error) {
	unlock, err := s.stores.LockKey(ctx, f.key())
	if err != nil {
		return 0, fmt.Errorf("ingest: wait for the file: %w", err)
	}
	defer unlock()

	if err := s.checkNew(ctx, f.sha256()); err != nil {
		return 0, err
	}
	if err := s.checkRoom(ctx, f.size); err != nil {
		return 0, err
	}
	meta := s.parse(ctx, f)
	d := buildDraft(meta, f.name)
	d.Format = f.format
	d.StorageKey = f.key()
	d.SHA256 = f.sha256()
	d.SizeBytes = f.size
	d.GenreIDs = genreIDs
	d.HasCover = len(meta.Cover) > 0
	bookID, err = s.storeAndImport(ctx, f, d)
	if err == nil && d.HasCover {
		s.covers.Wake()
	}
	return bookID, err
}

// checkRoom returns ErrLibraryFull if a file of this size does not fit in the library.
// Files added at the same time do not count each other, so it can go slightly over.
func (s *Service) checkRoom(ctx context.Context, size int64) error {
	if s.opts.MaxLibraryBytes <= 0 {
		return nil
	}
	total, err := s.catalog.TotalSize(ctx)
	if err != nil {
		return fmt.Errorf("ingest: %w", err)
	}
	if total+size > s.opts.MaxLibraryBytes {
		return ErrLibraryFull
	}
	return nil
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
	meta, err := parsers[f.format].Parse(ctx, f.file, f.size)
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
// backends are not touched.
func (s *Service) storeAndImport(ctx context.Context, f *received, d api.BookDraft) (bookID int64, err error) {
	backend, store := s.stores.Active()
	d.StorageBackend = backend
	existed, err := store.Exists(ctx, d.StorageKey)
	if err != nil {
		return 0, fmt.Errorf("ingest: look up file: %w", err)
	}
	if err := store.Put(ctx, d.StorageKey, io.NewSectionReader(f.file, 0, f.size), f.size); err != nil {
		return 0, fmt.Errorf("ingest: store file: %w", err)
	}
	bookID, _, err = s.catalog.ImportBook(ctx, d)
	if err == nil {
		return bookID, nil
	}

	// The request may be what was cancelled, so clean up without its context.
	ctx = context.WithoutCancel(ctx)
	newErr := s.checkNew(ctx, d.SHA256)
	if _, duplicate := errors.AsType[*DuplicateError](newErr); duplicate && errors.Is(err, api.ErrExists) {
		return 0, newErr // another process was faster
	}
	// Any doubt about whether a book uses the file means it stays.
	if !existed && newErr == nil && !errors.Is(err, api.ErrExists) {
		if delErr := store.Delete(ctx, d.StorageKey); delErr != nil {
			s.log.ErrorContext(ctx, "could not remove the file of a failed import", "backend", backend, "key", d.StorageKey, "err", delErr)
		}
	}
	return 0, fmt.Errorf("ingest: import book: %w", err)
}

// RetryCovers has the covers that could not be made tried again, and returns how many.
func (s *Service) RetryCovers(ctx context.Context) (int64, error) {
	n, err := s.catalog.RetryCoverJobs(ctx)
	if err != nil {
		return 0, fmt.Errorf("ingest: %w", err)
	}
	if n > 0 {
		s.covers.Wake()
	}
	return n, nil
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
