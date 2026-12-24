package ingest

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // decodes GIF covers
	"image/jpeg"
	_ "image/png" // decodes PNG covers
	"io"
	"log/slog"
	"os"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decodes WebP covers

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/comic"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/storage"
)

const (
	coverQuality = 80

	// Limits of the images to decode. Scaling needs 19 KB for every row, so the
	// height is limited too.
	maxCoverPixels = 40_000_000
	maxCoverHeight = 8_000

	// coverCheckEvery is how often the worker looks for jobs that nobody woke it for.
	coverCheckEvery = time.Minute
	// coverCleanupTimeout bounds what a job still does when the server shuts down.
	coverCleanupTimeout = 5 * time.Second
	// coverInterrupted is the last error of a job while it runs, so it stays there if the
	// server crashes.
	coverInterrupted = "interrupted"
)

// coverRetryWaits are the waits after each failed attempt. After one more it gives up.
var coverRetryWaits = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 12 * time.Hour}

// errBadCover means that the file of the book, or the cover in it, is broken: another
// attempt would fail in the same way.
var errBadCover = errors.New("bad cover")

// CoverWorker makes the covers of books in the background, one at a time: a large image
// takes 160 MB to decode. Its queue is the cover jobs of the catalog, so what a stopped or
// crashed server did not get to is done after the next start. Each cover goes to the
// backend active when its job runs.
type CoverWorker struct {
	stores  Stores
	catalog api.Catalog
	tempDir string
	disk    *limit.Disk
	log     *slog.Logger
	wake    chan struct{}
	now     func() time.Time // tests replace it
}

// NewCoverWorker returns a worker, which starts with Run. It downloads files to tempDir,
// which must be the one of the Service: that one removes what a crash leaves there. disk
// keeps space free there.
func NewCoverWorker(stores Stores, catalog api.Catalog, tempDir string, disk *limit.Disk, log *slog.Logger) *CoverWorker {
	return &CoverWorker{stores: stores, catalog: catalog, tempDir: tempDir, disk: disk, log: log, wake: make(chan struct{}, 1), now: time.Now}
}

// Wake has the worker look for jobs now. It never waits.
func (w *CoverWorker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default: // it is going to look anyway
	}
}

// Run makes covers until ctx is done, which also interrupts the one being made.
func (w *CoverWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(coverCheckEvery)
	defer ticker.Stop()
	for {
		w.runDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-ticker.C:
		}
	}
}

// runDue runs the jobs that are due. If the database fails, it leaves the rest for later.
func (w *CoverWorker) runDue(ctx context.Context) {
	for ctx.Err() == nil {
		job, found, err := w.catalog.NextCoverJob(ctx, w.now())
		if err == nil && found {
			err = w.runJob(ctx, job)
		}
		if err != nil && ctx.Err() == nil {
			w.log.ErrorContext(ctx, "could not work on the cover jobs", "err", err)
		}
		if err != nil || !found {
			return
		}
	}
}

// runJob makes one cover, and records what came of it. It only fails if the database does.
func (w *CoverWorker) runJob(ctx context.Context, job api.CoverJob) error {
	// The attempt counts before it starts. If an image ever crashes the server, the next
	// start does not begin with the same image, and in the end the job gives up.
	before := job
	job.Attempts++
	next := w.retryAt(job.Attempts)
	if err := w.catalog.SaveCoverJob(ctx, job, before.Attempts, next, coverInterrupted); err != nil {
		return err
	}
	err := w.makeCover(ctx, job)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil { // the server stops, which is not a failed attempt
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), coverCleanupTimeout)
		defer cancel()
		now := w.now()
		return w.catalog.SaveCoverJob(ctx, before, job.Attempts, &now, "")
	}
	if errors.Is(err, errBadCover) {
		next = nil
	} else {
		next = w.retryAt(job.Attempts)
	}
	if next == nil {
		w.log.ErrorContext(ctx, "gave up on a cover", "book_id", job.BookID, "attempts", job.Attempts, "err", err)
	} else {
		w.log.WarnContext(ctx, "cover failed", "book_id", job.BookID, "attempts", job.Attempts, "retry_at", *next, "err", err)
	}
	return w.catalog.SaveCoverJob(ctx, job, job.Attempts, next, err.Error())
}

// retryAt returns when to try a job again that has just failed for this many times, or nil
// for never.
func (w *CoverWorker) retryAt(attempts int) *time.Time {
	if attempts > len(coverRetryWaits) {
		return nil
	}
	at := w.now().Add(coverRetryWaits[attempts-1])
	return &at
}

// makeCover makes the cover of a book and ends its job, also if the file has none or the
// book is gone.
func (w *CoverWorker) makeCover(ctx context.Context, job api.CoverJob) error {
	large, small, err := w.readCover(ctx, job)
	if err != nil {
		return err
	}
	if large == nil {
		return w.catalog.DeleteCoverJob(ctx, job)
	}
	backend, store := w.stores.Active()
	version := rand.Text()
	smallKey := api.CoverKey(job.BookUID, version, api.CoverSmallWidth)
	largeKey := api.CoverKey(job.BookUID, version, api.CoverLargeWidth)
	err = putCover(ctx, store, smallKey, small)
	if err == nil {
		err = putCover(ctx, store, largeKey, large)
	}
	if err != nil {
		w.discard(ctx, store, smallKey, largeKey)
		return err
	}
	err = w.catalog.SetCover(ctx, job.BookID, job.BookUID, largeKey, backend)
	if errors.Is(err, api.ErrNotFound) { // deleted meanwhile, and its job too
		w.discard(ctx, store, smallKey, largeKey)
		return nil
	}
	// After any other error the book may have the cover all the same: a connection can
	// break after the commit. So the files stay; the cleanup knows whether they are in use.
	return err
}

// discard deletes files that no book uses.
func (w *CoverWorker) discard(ctx context.Context, store storage.Storage, keys ...string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), coverCleanupTimeout)
	defer cancel()
	for _, key := range keys {
		if err := store.Delete(ctx, key); err != nil {
			w.log.WarnContext(ctx, "could not delete an unused cover", "key", key, "err", err)
		}
	}
}

// readCover returns the cover in the file of a book in both sizes, or nil if there is none.
// The error is errBadCover if that is the fault of the file, and not of the storage.
func (w *CoverWorker) readCover(ctx context.Context, job api.CoverJob) (large, small image.Image, err error) {
	// The files come from users, so nothing in one may stop the worker, not even a panic
	// of a decoder.
	defer func() {
		if p := recover(); p != nil {
			large, small, err = nil, nil, fmt.Errorf("%w: panic: %v", errBadCover, p)
		}
	}()
	parser, ok := parsers[job.Format]
	if !ok {
		return nil, nil, fmt.Errorf("%w: unknown format %q", errBadCover, job.Format)
	}
	f, size, closeFile, err := w.openBook(ctx, job)
	if err != nil {
		return nil, nil, err
	}
	defer closeFile()
	meta, err := parser.Parse(ctx, f, size)
	if f.err != nil {
		return nil, nil, fmt.Errorf("read book: %w", f.err)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errBadCover, err)
	}
	if len(meta.Cover) == 0 {
		return nil, nil, nil
	}
	source, err := decodeCover(meta.Cover)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", errBadCover, err)
	}
	scaled := scaleCover(source, api.CoverLargeWidth)
	return scaled, scaleCover(scaled, api.CoverSmallWidth), nil
}

// bookFile is the file of a book. It remembers an error of the storage, which a parser can
// hide or take for a broken file.
type bookFile struct {
	r   io.ReaderAt
	err error
}

func (f *bookFile) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.r.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		f.err = err
	}
	return n, err
}

// openBook opens the file of a book. The parsers read here and there, each time a request
// to S3, so a file from there is downloaded first.
func (w *CoverWorker) openBook(ctx context.Context, job api.CoverJob) (f *bookFile, size int64, closeFile func(), err error) {
	store, err := w.stores.Get(job.StorageBackend)
	if err != nil {
		return nil, 0, nil, err
	}
	if job.StorageBackend != api.BackendLocal {
		return w.download(ctx, store, job.StorageKey)
	}
	stored, info, err := store.Open(ctx, job.StorageKey)
	if err != nil {
		return nil, 0, nil, err
	}
	return &bookFile{r: comic.ReaderAt(stored)}, info.Size, func() { _ = stored.Close() }, nil
}

// download copies the file at key to a temporary one, which closeFile removes.
func (w *CoverWorker) download(ctx context.Context, store storage.Storage, key string) (f *bookFile, size int64, closeFile func(), err error) {
	stored, info, err := store.Open(ctx, key)
	if err != nil {
		return nil, 0, nil, err
	}
	defer func() { _ = stored.Close() }()
	release, err := w.disk.Reserve(info.Size)
	if err != nil {
		return nil, 0, nil, err
	}
	tmp, err := os.CreateTemp(w.tempDir, tempPattern)
	if err != nil {
		release()
		return nil, 0, nil, fmt.Errorf("create temp file: %w", err)
	}
	closeFile = func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		release()
	}
	if _, err := io.Copy(tmp, stored); err != nil {
		closeFile()
		return nil, 0, nil, fmt.Errorf("download book: %w", err)
	}
	return &bookFile{r: tmp}, info.Size, closeFile, nil
}

func putCover(ctx context.Context, store storage.Storage, key string, img image.Image) error {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: coverQuality}); err != nil {
		return fmt.Errorf("encode cover: %w", err)
	}
	return store.Put(ctx, key, &buf, int64(buf.Len()))
}

// decodeCover decodes an image after checking its size, which a small file can
// claim to be huge.
func decodeCover(data []byte) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("read cover size: %w", err)
	}
	if err := checkCoverSize(config.Width, config.Height); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode cover: %w", err)
	}
	return img, nil
}

func checkCoverSize(width, height int) error {
	if width <= 0 || height <= 0 {
		return errors.New("cover has no pixels")
	}
	if height > maxCoverHeight || width > maxCoverPixels/height { // width*height can overflow
		return fmt.Errorf("cover of %dx%d pixels is too large", width, height)
	}
	return nil
}

// scaleCover returns the image on a white background, scaled down to the width if
// it is wider.
func scaleCover(source image.Image, width int) *image.RGBA {
	bounds := source.Bounds()
	size := bounds.Size()
	if size.X > width {
		size.Y = max(size.Y*width/size.X, 1)
		size.X = width
	}
	scaled := image.NewRGBA(image.Rectangle{Max: size})
	draw.Draw(scaled, scaled.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	if size == bounds.Size() {
		draw.Draw(scaled, scaled.Bounds(), source, bounds.Min, draw.Over)
	} else {
		draw.CatmullRom.Scale(scaled, scaled.Bounds(), source, bounds, draw.Over, nil)
	}
	return scaled
}
