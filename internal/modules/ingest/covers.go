package ingest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // decodes PNG covers
	"log/slog"
	"strconv"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decodes WebP covers

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/storage"
)

const (
	coverSmallWidth = 300
	coverLargeWidth = 600
	coverQuality    = 80

	// Limits of the images to decode. Scaling needs 19 KB for every row, so the
	// height is limited too.
	maxCoverPixels = 40_000_000
	maxCoverHeight = 8_000

	// coverQueueSize is small because each waiting image can have 10 MB.
	coverQueueSize   = 16
	coverEnqueueWait = 10 * time.Second
)

// CoverQueue makes the cover files of books in the background. Each cover goes to
// the backend active when its job runs.
type CoverQueue struct {
	stores      Stores
	catalog     api.Catalog
	log         *slog.Logger
	workers     int
	enqueueWait time.Duration

	jobs     chan coverJob
	stopping chan struct{} // closed when Run is told to stop
	senders  sync.RWMutex  // read-locked while sending, so Run can close jobs
}

type coverJob struct {
	bookID int64
	sha256 string // of the book's file
	image  []byte
}

// NewCoverQueue returns a queue with 1 or 2 workers, which start with Run.
func NewCoverQueue(stores Stores, catalog api.Catalog, log *slog.Logger, workers int) *CoverQueue {
	return &CoverQueue{
		stores:      stores,
		catalog:     catalog,
		log:         log,
		workers:     min(max(workers, 1), 2),
		enqueueWait: coverEnqueueWait,
		jobs:        make(chan coverJob, coverQueueSize),
		stopping:    make(chan struct{}),
	}
}

// Enqueue adds an encoded image as the cover of the book whose file has the hash
// sha256, and reports whether it was accepted. If the queue is full it waits a few seconds for a free slot. The image
// must not be modified afterwards.
func (q *CoverQueue) Enqueue(ctx context.Context, bookID int64, sha256 string, image []byte) bool {
	if err := q.send(ctx, coverJob{bookID: bookID, sha256: sha256, image: image}); err != nil {
		q.log.WarnContext(ctx, "cover dropped", "book_id", bookID, "err", err)
		return false
	}
	return true
}

func (q *CoverQueue) send(ctx context.Context, job coverJob) error {
	q.senders.RLock()
	defer q.senders.RUnlock()

	errStopping := errors.New("cover queue is stopping")
	select {
	case <-q.stopping: // jobs may be closed
		return errStopping
	default:
	}
	select {
	case q.jobs <- job: // even if ctx is done, because the book is already imported
		return nil
	default:
	}

	timer := time.NewTimer(q.enqueueWait)
	defer timer.Stop()
	select {
	case q.jobs <- job:
		return nil
	case <-q.stopping:
		return errStopping
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("cover queue is full")
	}
}

// Run processes the queue until ctx is done. It then refuses new images, finishes
// the ones already accepted and returns. It must be called only once.
func (q *CoverQueue) Run(ctx context.Context) {
	var workers sync.WaitGroup
	for range q.workers {
		workers.Go(func() {
			for job := range q.jobs {
				q.process(context.WithoutCancel(ctx), job)
			}
		})
	}
	<-ctx.Done()
	close(q.stopping)
	q.senders.Lock() // wait for the senders to notice
	close(q.jobs)
	q.senders.Unlock()
	workers.Wait()
}

// process makes the cover of one book. Images come from users, so nothing that
// goes wrong with one may stop the worker, not even a panic of a decoder.
func (q *CoverQueue) process(ctx context.Context, job coverJob) {
	defer func() {
		if p := recover(); p != nil {
			q.log.ErrorContext(ctx, "cover panicked", "book_id", job.bookID, "panic", p)
		}
	}()
	if err := q.makeCover(ctx, job); err != nil {
		q.log.ErrorContext(ctx, "cover failed", "book_id", job.bookID, "err", err)
	}
}

func (q *CoverQueue) makeCover(ctx context.Context, job coverJob) error {
	source, err := decodeCover(job.image)
	if err != nil {
		return err
	}
	large := scaleCover(source, coverLargeWidth)
	small := scaleCover(large, coverSmallWidth)

	// The book may have been deleted meanwhile. SQLite then gives its id to the
	// next book, which must not get this cover.
	id, found, err := q.catalog.BookIDBySHA256(ctx, job.sha256)
	if err != nil {
		return fmt.Errorf("look up book: %w", err)
	}
	if !found || id != job.bookID {
		return nil
	}

	old, err := q.catalog.BookFiles(ctx, job.bookID)
	if err != nil {
		return fmt.Errorf("look up cover: %w", err)
	}
	backend, store := q.stores.Active()
	smallKey, largeKey := coverKey(job.bookID, coverSmallWidth), coverKey(job.bookID, coverLargeWidth)
	err = putCover(ctx, store, smallKey, small)
	if err == nil {
		err = putCover(ctx, store, largeKey, large)
	}
	if err == nil {
		err = q.catalog.SetCover(ctx, job.bookID, largeKey, backend)
	}
	if err != nil {
		return errors.Join(err, store.Delete(ctx, smallKey), store.Delete(ctx, largeKey))
	}
	if old.CoverKey == largeKey && old.CoverBackend != backend {
		q.deleteOldCover(ctx, job.bookID, old.CoverBackend, backend, [2]string{smallKey, largeKey})
	}
	return nil
}

// deleteOldCover deletes the files of a cover replaced by one on another backend,
// unless the book's cover has moved away from newBackend since it was set. A
// failure only leaves orphan files, so it is logged.
func (q *CoverQueue) deleteOldCover(ctx context.Context, bookID int64, oldBackend, newBackend string, keys [2]string) {
	files, err := q.catalog.BookFiles(ctx, bookID)
	if err == nil && files.CoverBackend != newBackend {
		return // moved back by the move job, which may need the old files
	}
	if err == nil {
		var store storage.Storage
		if store, err = q.stores.Get(oldBackend); err == nil {
			err = errors.Join(store.Delete(ctx, keys[0]), store.Delete(ctx, keys[1]))
		}
	}
	if err != nil {
		q.log.WarnContext(ctx, "could not delete the old cover", "book_id", bookID, "backend", oldBackend, "err", err)
	}
}

func putCover(ctx context.Context, store storage.Storage, key string, img image.Image) error {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: coverQuality}); err != nil {
		return fmt.Errorf("encode cover: %w", err)
	}
	return store.Put(ctx, key, &buf, int64(buf.Len()))
}

// coverKey returns the storage key of the cover of a book in one width.
func coverKey(bookID int64, width int) string {
	return "covers/" + strconv.FormatInt(bookID, 10) + "/" + strconv.Itoa(width) + ".jpg"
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
