package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go-museion/internal/platform/limit"
)

// Scanner adds the books it finds in some folders. It never changes the folders.
type Scanner struct {
	svc   *Service
	paths []string
	log   *slog.Logger
	mu    sync.Mutex // held during a scan
	// stopped is closed by Stop. Scans asked for over HTTP need it, because a
	// shutdown does not cancel the context of a request.
	stopped chan struct{}
	stop    sync.Once
	// The clock of Run; tests replace them.
	now       func() time.Time
	newTicker func(time.Duration) (ticks <-chan time.Time, stop func())
}

// NewScanner returns a Scanner that adds the books in paths, and in the folders
// inside them, through svc. Its scheduled scans follow the scan interval of the
// server options of svc.
func NewScanner(svc *Service, paths []string, log *slog.Logger) *Scanner {
	return &Scanner{
		svc: svc, paths: paths, log: log, stopped: make(chan struct{}),
		now: time.Now, newTicker: newTicker,
	}
}

// Stop interrupts the scan that is running, waits for it to return and refuses
// new ones. It can be called more than once.
func (s *Scanner) Stop() {
	s.stop.Do(func() { close(s.stopped) })
	s.mu.Lock() // a scan holds it until it returns
	defer s.mu.Unlock()
}

func (s *Scanner) isStopped() bool {
	select {
	case <-s.stopped:
		return true
	default:
		return false
	}
}

// ScanResult counts the files of a scan. Skipped are those the library already
// has. Failed also counts folders that could not be read; the log has the causes.
type ScanResult struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"`
	Failed  int `json:"failed"`
}

// scanCheckEvery is how often Run reads the scan interval. A changed interval
// applies within this time.
const scanCheckEvery = time.Minute

// Run starts the scheduled scans and returns when ctx is cancelled. Every minute
// it reads the scan interval of the server options, and scans when that much time
// has passed since the start of the last scheduled scan; the first check is right
// away. An interval of 0 turns the scans off until it changes. Run returns at
// once if there is nothing to scan. Run it in its own goroutine.
func (s *Scanner) Run(ctx context.Context) {
	if len(s.paths) == 0 {
		return
	}
	ticks, stop := s.newTicker(scanCheckEvery)
	defer stop()
	var last time.Time // of the last scheduled scan; zero before the first
	now := s.now()
	for {
		interval := s.svc.server.Current().ScanInterval
		if interval > 0 && (last.IsZero() || now.Sub(last) >= interval) {
			last = now
			s.scheduledScan(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			now = s.now()
		}
	}
}

func (s *Scanner) scheduledScan(ctx context.Context) {
	res, err := s.Scan(ctx)
	switch {
	case err != nil && ctx.Err() == nil && !s.isStopped():
		s.log.WarnContext(ctx, "scheduled scan failed", "err", err)
	case err == nil:
		s.log.InfoContext(ctx, "scanned the library folders", "added", res.Added, "skipped", res.Skipped, "failed", res.Failed)
	}
}

func newTicker(d time.Duration) (ticks <-chan time.Time, stop func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// Scan looks at every book file once. A file that cannot be added does not stop
// it, unless there is no room for more: that is limit.ErrDiskFull or ErrLibraryFull. It
// returns ErrScanRunning if another scan is running, ErrScannerStopped if
// Stop interrupts it, and the error of ctx if that is cancelled.
func (s *Scanner) Scan(ctx context.Context) (ScanResult, error) {
	if !s.mu.TryLock() {
		return ScanResult{}, ErrScanRunning
	}
	defer s.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if s.isStopped() { // the goroutine might only notice after the first file
		return ScanResult{}, ErrScannerStopped
	}
	go func() {
		select {
		case <-s.stopped:
			cancel()
		case <-ctx.Done():
		}
	}()

	var res ScanResult
	for _, root := range s.paths {
		if err := s.walk(ctx, &res, root); err != nil {
			return res, err
		}
	}
	if s.svc.opts.OnScan != nil {
		s.svc.opts.OnScan()
	}
	return res, nil
}

func (s *Scanner) walk(ctx context.Context, res *ScanResult, root string) error {
	// WalkDir does not follow links, but the admin may well have chosen one.
	dir, err := filepath.EvalSymlinks(root)
	if err != nil {
		s.log.WarnContext(ctx, "could not scan a folder", "path", root, "err", err)
		res.Failed++
		return nil
	}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		return s.visit(ctx, res, dir, path, d, err)
	})
	if s.isStopped() {
		return ErrScannerStopped
	}
	return err
}

// visit handles one entry of the walk. It only returns an error to stop the scan.
func (s *Scanner) visit(ctx context.Context, res *ScanResult, root, path string, d fs.DirEntry, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		s.log.WarnContext(ctx, "could not scan a folder", "path", path, "err", err)
		res.Failed++
		return nil
	}
	if path != root && strings.HasPrefix(d.Name(), ".") {
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	}
	if !d.Type().IsRegular() || !hasBookExtension(path) {
		return nil
	}
	err = s.addFile(ctx, path)
	if err == nil || ctx.Err() == nil { // the end of the scan is not the file's fault
		s.svc.imported(sourceScan, err)
	}
	s.count(ctx, res, path, err)
	if noRoom(err) {
		return fmt.Errorf("at %s: %w", path, err)
	}
	return ctx.Err()
}

func (s *Scanner) count(ctx context.Context, res *ScanResult, path string, err error) {
	if err == nil {
		res.Added++
		return
	}
	if _, ok := errors.AsType[*DuplicateError](err); ok {
		res.Skipped++
		return
	}
	res.Failed++
	if ctx.Err() == nil {
		s.log.WarnContext(ctx, "could not add a scanned file", "path", path, "err", err)
	}
}

// addFile ingests one file. It hashes it first, so that on a repeated scan the
// files the library already has are read but not copied.
func (s *Scanner) addFile(ctx context.Context, path string) error {
	f, err := os.Open(path) //nolint:gosec // the path is from a folder the admin chose
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > s.svc.maxBytes() {
		return ErrTooLarge
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, &sourceReader{cancelled: ctx.Err, r: f}); err != nil {
		return fmt.Errorf("hash file: %w", err)
	}
	if err := s.svc.checkNew(ctx, hex.EncodeToString(hash.Sum(nil))); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = s.svc.Ingest(ctx, Source{Name: filepath.Base(path), Reader: f, Size: info.Size()}, nil)
	return err
}

// noRoom reports whether err means that no more books fit.
func noRoom(err error) bool {
	return errors.Is(err, limit.ErrDiskFull) || errors.Is(err, ErrLibraryFull)
}

func hasBookExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".epub", ".pdf", ".cbz", ".cbr":
		return true
	default:
		return false
	}
}
