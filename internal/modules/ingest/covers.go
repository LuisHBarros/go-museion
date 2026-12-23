package ingest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // decodes GIF covers
	"image/jpeg"
	_ "image/png" // decodes PNG covers
	"log/slog"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decodes WebP covers

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/storage"
)

const (
	coverQuality = 80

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

// coverJob is the cover to make for one import. SQLite gives the id of a deleted book to
// the next one, even to the same file imported again, so the uid says which book it is for.
type coverJob struct {
	bookID  int64
	bookUID string
	image   []byte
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

// Enqueue adds an encoded image as the cover of the book with this id and uid, and
// reports whether it was accepted. If the queue is full it waits a few seconds for a free
// slot. The image must not be modified afterwards.
func (q *CoverQueue) Enqueue(ctx context.Context, bookID int64, bookUID string, image []byte) bool {
	if err := q.send(ctx, coverJob{bookID: bookID, bookUID: bookUID, image: image}); err != nil {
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
	large := scaleCover(source, api.CoverLargeWidth)
	small := scaleCover(large, api.CoverSmallWidth)

	// The book may have been deleted meanwhile, and its id be another book's, which has
	// its own job. If that happens after this check, SetCover finds no such uid.
	old, err := q.catalog.BookFiles(ctx, job.bookID)
	if errors.Is(err, api.ErrNotFound) || err == nil && old.BookUID != job.bookUID {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look up cover: %w", err)
	}

	backend, store := q.stores.Active()
	smallKey, largeKey := api.CoverKey(job.bookUID, api.CoverSmallWidth), api.CoverKey(job.bookUID, api.CoverLargeWidth)
	created, err := putNew(ctx, store, nil, smallKey, small)
	if err == nil {
		created, err = putNew(ctx, store, created, largeKey, large)
	}
	if err == nil {
		err = q.catalog.SetCover(ctx, job.bookID, job.bookUID, largeKey, backend)
	}
	if err != nil {
		for _, key := range created {
			err = errors.Join(err, store.Delete(ctx, key))
		}
		return err
	}
	if old.CoverKey == largeKey && old.CoverBackend != backend {
		q.deleteOldCover(ctx, job.bookID, old.CoverBackend, backend, [2]string{smallKey, largeKey})
	}
	return nil
}

// putNew stores img under key and returns created with key added, if nothing was there
// before: only those may be deleted when a later step fails. A cover that was there is
// the one the book shows, and a Put that fails leaves it as it was.
func putNew(ctx context.Context, store storage.Storage, created []string, key string, img image.Image) ([]string, error) {
	existed, err := store.Exists(ctx, key)
	if err != nil {
		return created, fmt.Errorf("look for cover: %w", err)
	}
	if err := putCover(ctx, store, key, img); err != nil || existed {
		return created, err
	}
	return append(created, key), nil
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
