package ingest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/storage"
)

// coverFakeStore is a storage.Storage in memory.
type coverFakeStore struct {
	storage.Storage // panics on methods the queue should not call

	mu      sync.Mutex
	objects map[string][]byte
	failPut string        // key whose Put fails
	block   chan struct{} // if set, Put waits until it is closed

	existsErr error
}

func (s *coverFakeStore) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if s.block != nil {
		<-s.block
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if int64(len(data)) != size {
		return errors.New("wrong size")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == s.failPut {
		return errors.New("disk full")
	}
	s.objects[key] = data
	return nil
}

func (s *coverFakeStore) Exists(_ context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.objects[key]
	return ok, s.existsErr
}

func (s *coverFakeStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return ctx.Err()
}

func (s *coverFakeStore) keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for key := range s.objects {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// coverFakeCatalog is an api.Catalog that records the covers.
type coverFakeCatalog struct {
	api.Catalog

	mu         sync.Mutex
	covers     map[int64]string // keys by book
	backends   map[int64]string // of the covers
	err        error            // of SetCover
	filesErr   error            // of BookFiles
	replaced   bool             // the books were deleted, and their ids are of other books
	afterFiles func()           // runs after BookFiles has its answer
}

// coverUID is the uid of the book that got this id first.
func coverUID(bookID int64) string { return "uid" + strconv.FormatInt(bookID, 10) }

// uid returns the uid of the book that has this id now.
func (c *coverFakeCatalog) uid(bookID int64) string {
	if c.replaced {
		return "next" + strconv.FormatInt(bookID, 10)
	}
	return coverUID(bookID)
}

func (c *coverFakeCatalog) SetCover(ctx context.Context, bookID int64, bookUID, key, backend string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	if bookUID != c.uid(bookID) {
		return api.ErrNotFound
	}
	c.covers[bookID] = key
	c.backends[bookID] = backend
	return ctx.Err()
}

func (c *coverFakeCatalog) BookFiles(_ context.Context, bookID int64) (api.StoredFiles, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	files := api.StoredFiles{BookID: bookID, BookUID: c.uid(bookID), CoverKey: c.covers[bookID], CoverBackend: c.backends[bookID]}
	if c.afterFiles != nil {
		c.afterFiles()
	}
	return files, c.filesErr
}

type coverFixture struct {
	store   *coverFakeStore // the local backend, active at first
	s3      *coverFakeStore
	stores  *storage.Registry
	catalog *coverFakeCatalog
	logs    *bytes.Buffer // read it only after the queue has stopped
	queue   *CoverQueue
}

func newCoverFixture(workers int) *coverFixture {
	f := &coverFixture{
		store:   &coverFakeStore{objects: map[string][]byte{}},
		s3:      &coverFakeStore{objects: map[string][]byte{}},
		catalog: &coverFakeCatalog{covers: map[int64]string{}, backends: map[int64]string{}},
		logs:    &bytes.Buffer{},
	}
	f.stores = storage.NewRegistry(f.store)
	if err := f.stores.Set(storage.BackendS3, f.s3); err != nil {
		panic(err)
	}
	f.queue = NewCoverQueue(f.stores, f.catalog, slog.New(slog.NewTextHandler(f.logs, nil)), workers)
	return f
}

// addCover gives the book 1, whose uid is uid, a cover on the local backend and returns
// the keys of both sizes.
func (f *coverFixture) addCover(uid string) (keys []string) {
	for _, width := range []int{api.CoverSmallWidth, api.CoverLargeWidth} {
		key := api.CoverKey(uid, width)
		f.store.objects[key] = []byte("of " + uid)
		keys = append(keys, key)
	}
	f.catalog.covers[1], f.catalog.backends[1] = keys[1], storage.BackendLocal
	return keys
}

// coverRunAll processes the images as the covers of books 1, 2 and so on.
func (f *coverFixture) coverRunAll(t *testing.T, images ...[]byte) {
	t.Helper()
	for i, img := range images {
		if !f.queue.Enqueue(t.Context(), int64(i+1), coverUID(int64(i+1)), img) {
			t.Fatalf("image %d was not queued", i+1)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f.queue.Run(ctx)
}

func (f *coverFixture) checkCoverSize(t *testing.T, key string, want image.Point) {
	t.Helper()
	got, err := jpeg.DecodeConfig(bytes.NewReader(f.store.objects[key]))
	if err != nil {
		t.Errorf("%s: %v", key, err)
	} else if got.Width != want.X || got.Height != want.Y {
		t.Errorf("%s is %dx%d, want %v", key, got.Width, got.Height, want)
	}
}

func coverPNG(t *testing.T, width, height int, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func coverJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// coverHugePNG is a PNG header that claims the size, without any pixels.
func coverHugePNG(width, height uint32) []byte {
	chunk := []byte("IHDR")
	chunk = binary.BigEndian.AppendUint32(chunk, width)
	chunk = binary.BigEndian.AppendUint32(chunk, height)
	chunk = append(chunk, 8, 6, 0, 0, 0)
	data := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d")
	data = append(data, chunk...)
	return binary.BigEndian.AppendUint32(data, crc32.ChecksumIEEE(chunk))
}

func TestCoverQueueSizes(t *testing.T) {
	webp, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name         string
		image        []byte
		small, large image.Point
	}{
		{"large png", coverPNG(t, 1200, 1800, color.Black), image.Pt(300, 450), image.Pt(600, 900)},
		{"large jpeg", coverJPEG(t, 1000, 500), image.Pt(300, 150), image.Pt(600, 300)},
		{"between both sizes", coverPNG(t, 400, 600, color.Black), image.Pt(300, 450), image.Pt(400, 600)},
		{"exact size", coverJPEG(t, 600, 900), image.Pt(300, 450), image.Pt(600, 900)},
		{"small", coverPNG(t, 100, 150, color.Black), image.Pt(100, 150), image.Pt(100, 150)},
		{"very wide", coverPNG(t, 3000, 1, color.Black), image.Pt(300, 1), image.Pt(600, 1)},
		{"webp", webp, image.Pt(1, 1), image.Pt(1, 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCoverFixture(1)
			f.coverRunAll(t, tt.image)
			f.checkCoverSize(t, "covers/uid1/300.jpg", tt.small)
			f.checkCoverSize(t, "covers/uid1/600.jpg", tt.large)
			if got := f.catalog.covers[1]; got != "covers/uid1/600.jpg" {
				t.Errorf("cover key = %q", got)
			}
			if got := f.catalog.backends[1]; got != storage.BackendLocal {
				t.Errorf("cover backend = %q, want local", got)
			}
			if f.logs.Len() != 0 {
				t.Errorf("unexpected log output:\n%s", f.logs)
			}
		})
	}
}

func TestCoverQueueFlattensTransparency(t *testing.T) {
	f := newCoverFixture(1)
	f.coverRunAll(t,
		coverPNG(t, 1000, 1000, color.Transparent),
		coverPNG(t, 50, 50, color.Transparent), // not resized
		coverPNG(t, 1000, 1000, color.NRGBA{R: 255, A: 255}),
	)
	for key, want := range map[string]color.RGBA{
		"covers/uid1/600.jpg": {255, 255, 255, 255},
		"covers/uid1/300.jpg": {255, 255, 255, 255},
		"covers/uid2/600.jpg": {255, 255, 255, 255},
		"covers/uid3/300.jpg": {255, 0, 0, 255},
	} {
		img, err := jpeg.Decode(bytes.NewReader(f.store.objects[key]))
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		got := color.RGBAModel.Convert(img.At(20, 20)).(color.RGBA)
		for i, d := range []int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B)} {
			if d < -4 || d > 4 {
				t.Errorf("%s: channel %d of %v is not near %v", key, i, got, want)
			}
		}
	}
}

// A bad image is logged, stores nothing and does not stop the worker.
func TestCoverQueueBadImages(t *testing.T) {
	image.RegisterFormat("coverpanic", "COVERPANIC",
		func(io.Reader) (image.Image, error) { panic("decoder bug") },
		func(io.Reader) (image.Config, error) { return image.Config{Width: 1, Height: 1}, nil })
	image.RegisterFormat("coverempty", "COVEREMPTY",
		func(io.Reader) (image.Image, error) { return image.NewGray(image.Rectangle{}), nil },
		func(io.Reader) (image.Config, error) { return image.Config{Width: 0, Height: 1}, nil })

	good := coverPNG(t, 10, 10, color.Black)
	tests := []struct {
		name  string
		image []byte
		log   string
	}{
		{"nil", nil, "unknown format"},
		{"not an image", []byte("<svg></svg>"), "unknown format"},
		{"truncated", coverPNG(t, 700, 700, color.Black)[:200], "decode cover"},
		{"too many pixels", coverHugePNG(8000, 5001), "too large"},
		{"overflowing size", coverHugePNG(1<<31-1, 1<<31-1), "png"},
		{"too tall", coverHugePNG(10, 100_000), "too large"},
		{"no pixels", []byte("COVEREMPTY"), "no pixels"},
		{"panic", []byte("COVERPANIC"), "decoder bug"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCoverFixture(1)
			f.coverRunAll(t, tt.image, good)
			if got, want := f.store.keys(), []string{"covers/uid2/300.jpg", "covers/uid2/600.jpg"}; !slices.Equal(got, want) {
				t.Errorf("stored %q, want %q", got, want)
			}
			if _, ok := f.catalog.covers[1]; ok {
				t.Error("the cover was set")
			}
			if !strings.Contains(f.logs.String(), tt.log) || !strings.Contains(f.logs.String(), "book_id=1") {
				t.Errorf("log does not mention %q and the book:\n%s", tt.log, f.logs)
			}
		})
	}
}

func TestCheckCoverSize(t *testing.T) {
	const maxInt = int(^uint(0) >> 1)
	tests := []struct {
		width, height int
		ok            bool
	}{
		{1, 1, true},
		{8000, 5000, true},
		{8000, 5001, false},
		{100, 8000, true},
		{100, 8001, false},
		{0, 10, false},
		{10, 0, false},
		{-5, -5, false},
		{maxInt, maxInt, false},
		{maxInt, 2, false},
		{1 << 32, 1 << 32, false},
	}
	for _, tt := range tests {
		if err := checkCoverSize(tt.width, tt.height); (err == nil) != tt.ok {
			t.Errorf("checkCoverSize(%d, %d) = %v, want ok %v", tt.width, tt.height, err, tt.ok)
		}
	}
}

func TestCoverQueueCleansUpAfterFailure(t *testing.T) {
	tests := []struct {
		name  string
		setUp func(*coverFixture)
		log   string
	}{
		{"SetCover", func(f *coverFixture) { f.catalog.err = api.ErrNotFound }, "library: not found"},
		{"first Put", func(f *coverFixture) { f.store.failPut = "covers/uid1/300.jpg" }, "disk full"},
		{"second Put", func(f *coverFixture) { f.store.failPut = "covers/uid1/600.jpg" }, "disk full"},
		{"look for the old one", func(f *coverFixture) { f.store.existsErr = errors.New("no network") }, "no network"},
		{"BookFiles", func(f *coverFixture) { f.catalog.filesErr = errors.New("database gone") }, "database gone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCoverFixture(1)
			tt.setUp(f)
			f.coverRunAll(t, coverPNG(t, 10, 10, color.Black))
			if keys := f.store.keys(); len(keys) != 0 {
				t.Errorf("left %q", keys)
			}
			if len(f.catalog.covers) != 0 {
				t.Errorf("covers = %v, want none", f.catalog.covers)
			}
			if !strings.Contains(f.logs.String(), tt.log) {
				t.Errorf("failure was not logged:\n%s", f.logs)
			}
		})
	}
}

// A failure only deletes what the job added. The cover that the book shows must stay.
func TestCoverQueueKeepsTheOldCoverAfterFailure(t *testing.T) {
	for name, fail := range map[string]func(*coverFixture){
		"first Put":  func(f *coverFixture) { f.store.failPut = "covers/uid1/300.jpg" },
		"second Put": func(f *coverFixture) { f.store.failPut = "covers/uid1/600.jpg" },
		"SetCover":   func(f *coverFixture) { f.catalog.err = errors.New("database gone") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newCoverFixture(1)
			want := f.addCover("uid1")
			fail(f)
			f.coverRunAll(t, coverPNG(t, 10, 10, color.Black))
			if got := f.store.keys(); !slices.Equal(got, want) {
				t.Errorf("stored %q, want %q", got, want)
			}
			if f.logs.Len() == 0 {
				t.Error("failure was not logged")
			}
		})
	}
}

func TestNewCoverQueueClampsWorkers(t *testing.T) {
	for workers, want := range map[int]int{-1: 1, 0: 1, 1: 1, 2: 2, 50: 2} {
		if got := newCoverFixture(workers).queue.workers; got != want {
			t.Errorf("NewCoverQueue with %d workers has %d, want %d", workers, got, want)
		}
	}
}

// coverFill queues as many images as fit without a worker.
func coverFill(t *testing.T, f *coverFixture) {
	t.Helper()
	img := coverPNG(t, 2, 2, color.Black)
	for i := range coverQueueSize {
		if !f.queue.Enqueue(t.Context(), int64(i+1), coverUID(int64(i+1)), img) {
			t.Fatalf("image %d was not queued", i+1)
		}
	}
}

func TestCoverQueueFullTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCoverFixture(1)
		coverFill(t, f)
		start := time.Now()
		if f.queue.Enqueue(t.Context(), 99, coverUID(99), nil) {
			t.Error("Enqueue on a full queue succeeded")
		}
		if d := time.Since(start); d != 10*time.Second {
			t.Errorf("waited %v, want 10s", d)
		}
		if !strings.Contains(f.logs.String(), "book_id=99") {
			t.Errorf("drop was not logged:\n%s", f.logs)
		}
	})
}

func TestCoverQueueFullStopsOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCoverFixture(1)
		coverFill(t, f)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		if f.queue.Enqueue(ctx, 99, coverUID(99), nil) {
			t.Error("Enqueue on a full queue succeeded")
		}
		if d := time.Since(start); d != time.Second {
			t.Errorf("waited %v, want 1s", d)
		}
		if !strings.Contains(f.logs.String(), "book_id=99") {
			t.Errorf("drop was not logged:\n%s", f.logs)
		}
	})
}

func TestCoverQueueWaitsForASlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCoverFixture(1)
		coverFill(t, f)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		time.AfterFunc(5*time.Second, func() {
			defer close(done)
			f.queue.Run(ctx)
		})
		if !f.queue.Enqueue(t.Context(), 99, coverUID(99), coverPNG(t, 2, 2, color.Black)) {
			t.Error("Enqueue did not wait for the worker")
		}
		cancel()
		<-done
		if got, want := len(f.catalog.covers), coverQueueSize+1; got != want {
			t.Errorf("%d covers set, want %d", got, want)
		}
	})
}

// On shutdown the job being processed and the buffered ones are finished.
func TestCoverQueueFinishesOnCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCoverFixture(2)
		f.store.block = make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			f.queue.Run(ctx)
		}()
		for id := range int64(5) {
			if !f.queue.Enqueue(t.Context(), id, coverUID(id), coverPNG(t, 2, 2, color.Black)) {
				t.Fatalf("image %d was not queued", id)
			}
		}
		synctest.Wait() // both workers are inside Put
		cancel()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("Run returned before finishing the jobs")
		default:
		}
		close(f.store.block)
		<-done
		if got := len(f.catalog.covers); got != 5 {
			t.Errorf("%d covers set, want 5", got)
		}
		if f.logs.Len() != 0 {
			t.Errorf("unexpected log output:\n%s", f.logs)
		}
		// Nobody would process it any more.
		if f.queue.Enqueue(t.Context(), 99, coverUID(99), nil) {
			t.Error("Enqueue after Run has stopped succeeded")
		}
	})
}

// Every image accepted while the queue is shutting down is processed.
func TestCoverQueueConcurrentShutdown(t *testing.T) {
	f := newCoverFixture(2)
	img := coverPNG(t, 2, 2, color.Black)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { f.queue.Run(ctx) })

	var mu sync.Mutex
	accepted := 0
	for worker := range int64(8) {
		wg.Go(func() {
			for i := range int64(50) {
				if f.queue.Enqueue(t.Context(), worker*100+i, coverUID(worker*100+i), img) {
					mu.Lock()
					accepted++
					mu.Unlock()
				}
				if worker == 0 && i == 10 {
					cancel()
				}
			}
		})
	}
	wg.Wait()
	cancel()
	if got := len(f.catalog.covers); got != accepted {
		t.Errorf("%d covers set, but %d accepted", got, accepted)
	}
}

// SQLite gives the id of a deleted book to the next one, which can be the same file
// imported again. Its cover must stay whenever that happens, also if the storage fails.
func TestCoverQueueSkipsReplacedBook(t *testing.T) {
	for name, setUp := range map[string]func(*coverFixture){
		"before the job": func(f *coverFixture) { f.catalog.replaced = true },
		"during the job": func(f *coverFixture) { f.catalog.afterFiles = func() { f.catalog.replaced = true } },
		"before the job, failing Put": func(f *coverFixture) {
			f.catalog.replaced = true
			f.store.failPut = "covers/next1/300.jpg"
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCoverFixture(1)
			next := f.addCover("next1")
			setUp(f)
			f.coverRunAll(t, coverPNG(t, 10, 10, color.Black))
			if got := f.store.keys(); !slices.Equal(got, next) {
				t.Errorf("stored %q, want only the cover of the next book", got)
			}
			if a, b := string(f.store.objects[next[0]]), string(f.store.objects[next[1]]); a != "of next1" || b != "of next1" {
				t.Errorf("the cover of the next book was replaced by %d and %d bytes", len(a), len(b))
			}
			if got := f.catalog.covers[1]; got != next[1] {
				t.Errorf("cover key = %q, want the one of the next book", got)
			}
		})
	}
}

// A cover goes to the backend active when its job runs, which is recorded, and
// the old cover on another backend is deleted.
func TestCoverQueueUsesActiveBackend(t *testing.T) {
	f := newCoverFixture(1)
	f.store.objects["covers/uid1/300.jpg"] = []byte("old")
	f.store.objects["covers/uid1/600.jpg"] = []byte("old")
	f.store.objects["covers/uid2/600.jpg"] = []byte("of another book")
	f.catalog.covers[1], f.catalog.backends[1] = "covers/uid1/600.jpg", storage.BackendLocal
	if err := f.stores.SetActive(storage.BackendS3); err != nil {
		t.Fatal(err)
	}
	f.coverRunAll(t, coverPNG(t, 10, 10, color.Black))
	if got := f.catalog.backends[1]; got != storage.BackendS3 {
		t.Errorf("cover backend = %q, want s3", got)
	}
	if got, want := f.s3.keys(), []string{"covers/uid1/300.jpg", "covers/uid1/600.jpg"}; !slices.Equal(got, want) {
		t.Errorf("s3 has %q, want %q", got, want)
	}
	if got, want := f.store.keys(), []string{"covers/uid2/600.jpg"}; !slices.Equal(got, want) {
		t.Errorf("local has %q, want %q", got, want)
	}
	if f.logs.Len() != 0 {
		t.Errorf("unexpected log output:\n%s", f.logs)
	}
}
