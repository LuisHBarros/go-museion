package ingest

import (
	"archive/zip"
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
	"os"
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

// coverStore is a storage.Storage in memory. A Put or Open whose key contains fail fails.
type coverStore struct {
	storage.Storage // panics on methods the worker should not call

	mu      sync.Mutex
	objects map[string][]byte
	fail    string
	readErr error  // of the files opened
	onPut   func() // runs before each Put, which then fails if its context is done
}

func (s *coverStore) check(key string) error {
	if s.fail != "" && strings.Contains(key, s.fail) {
		return errors.New("storage is down")
	}
	return nil
}

func (s *coverStore) Put(ctx context.Context, key string, r io.Reader, _ int64) error {
	if s.onPut != nil {
		s.onPut()
	}
	data, err := io.ReadAll(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := errors.Join(ctx.Err(), err, s.check(key)); err != nil {
		return err
	}
	s.objects[key] = data
	return nil
}

type coverStoreFile struct {
	*bytes.Reader
	err error
}

func (f coverStoreFile) Close() error { return nil }

func (f coverStoreFile) ReadAt(p []byte, off int64) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	return f.Reader.ReadAt(p, off)
}

func (s *coverStore) Open(_ context.Context, key string) (io.ReadSeekCloser, storage.ObjectInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(key); err != nil {
		return nil, storage.ObjectInfo{}, err
	}
	data, ok := s.objects[key]
	if !ok {
		return nil, storage.ObjectInfo{}, storage.ErrNotFound
	}
	return coverStoreFile{bytes.NewReader(data), s.readErr}, storage.ObjectInfo{Size: int64(len(data))}, nil
}

func (s *coverStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return ctx.Err()
}

// covers returns the keys of the stored covers.
func (s *coverStore) covers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for key := range s.objects {
		if strings.HasPrefix(key, api.CoverKeyPrefix) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// coverRow is a row of cover_jobs, and the cover of its book.
type coverRow struct {
	job       api.CoverJob
	next      *time.Time
	lastError string
	done      bool // the job was deleted
	cover     string
	backend   string
}

// coverCatalog is an api.Catalog with only cover jobs, by book.
type coverCatalog struct {
	api.Catalog

	mu       sync.Mutex
	rows     map[int64]*coverRow
	setErr   error
	nextErr  error
	onChange func() // runs before SetCover
}

func (c *coverCatalog) row(id int64) coverRow {
	c.mu.Lock()
	defer c.mu.Unlock()
	return *c.rows[id]
}

func (c *coverCatalog) NextCoverJob(_ context.Context, now time.Time) (api.CoverJob, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var due *coverRow
	for _, r := range c.rows {
		if !r.done && r.next != nil && !r.next.After(now) && (due == nil || r.job.BookID < due.job.BookID) {
			due = r
		}
	}
	if due == nil || c.nextErr != nil {
		return api.CoverJob{}, false, c.nextErr
	}
	return due.job, true, nil
}

func (c *coverCatalog) SaveCoverJob(ctx context.Context, job api.CoverJob, was int, next *time.Time, lastError string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.rows[job.BookID]; r != nil && r.job.Attempts == was {
		r.job, r.next, r.lastError = job, next, lastError
	}
	return ctx.Err()
}

func (c *coverCatalog) DeleteCoverJob(_ context.Context, job api.CoverJob) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows[job.BookID].done = true
	return nil
}

func (c *coverCatalog) SetCover(ctx context.Context, id int64, uid, key, backend string) error {
	if c.onChange != nil {
		c.onChange()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := errors.Join(ctx.Err(), c.setErr); err != nil {
		return err
	}
	r := c.rows[id]
	if r == nil || r.job.BookUID != uid {
		return api.ErrNotFound
	}
	r.cover, r.backend, r.done = key, backend, true
	return nil
}

type coverFixture struct {
	local   *coverStore // active at first
	s3      *coverStore
	stores  *storage.Registry
	catalog *coverCatalog
	logs    *bytes.Buffer // read it only while the worker does not run
	worker  *CoverWorker
	clock   time.Time
	tmp     string
}

func newCoverFixture(t *testing.T) *coverFixture {
	t.Helper()
	f := &coverFixture{
		local:   &coverStore{objects: map[string][]byte{}},
		s3:      &coverStore{objects: map[string][]byte{}},
		catalog: &coverCatalog{rows: map[int64]*coverRow{}},
		logs:    &bytes.Buffer{},
		clock:   time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
		tmp:     t.TempDir(),
	}
	f.stores = storage.NewRegistry(f.local)
	if err := f.stores.Set(storage.BackendS3, f.s3); err != nil {
		t.Fatal(err)
	}
	f.worker = NewCoverWorker(f.stores, f.catalog, f.tmp, nil, slog.New(slog.NewTextHandler(f.logs, nil)))
	f.worker.now = func() time.Time { return f.clock }
	return f
}

// add adds a book, with ids from 1, whose file is on the backend, and its job.
func (f *coverFixture) add(backend string, file []byte) {
	id := int64(len(f.catalog.rows) + 1)
	name := strconv.FormatInt(id, 10)
	key := api.BookKeyPrefix + name + ".cbz"
	store := map[string]*coverStore{storage.BackendLocal: f.local, storage.BackendS3: f.s3}[backend]
	store.objects[key] = file
	due := f.clock
	f.catalog.rows[id] = &coverRow{next: &due, job: api.CoverJob{
		BookID: id, BookUID: "uid" + name, Format: "cbz", StorageKey: key, StorageBackend: backend,
	}}
}

// checkCover checks that the book has a cover on the store, and returns the images.
func (f *coverFixture) checkCover(t *testing.T, id int64, store *coverStore) (small, large image.Image) {
	t.Helper()
	r := f.catalog.row(id)
	if !r.done || r.cover == "" {
		t.Fatalf("book %d has no cover: %+v; log:\n%s", id, r, f.logs)
	}
	if !strings.HasPrefix(r.cover, api.CoverKeyPrefix+r.job.BookUID+"/") {
		t.Errorf("cover key = %q", r.cover)
	}
	decode := func(key string) image.Image {
		img, err := jpeg.Decode(bytes.NewReader(store.objects[key]))
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return img
	}
	return decode(api.CoverKeyNextTo(r.cover, api.CoverSmallWidth)), decode(r.cover)
}

// comicOf returns a CBZ whose first page, and so its cover, is this image.
func comicOf(t *testing.T, page []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("1.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(page); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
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

func TestCoverSizes(t *testing.T) {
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
			f := newCoverFixture(t)
			f.add(storage.BackendLocal, comicOf(t, tt.image))
			f.worker.runDue(t.Context())
			small, large := f.checkCover(t, 1, f.local)
			if small.Bounds().Size() != tt.small || large.Bounds().Size() != tt.large {
				t.Errorf("sizes = %v and %v, want %v and %v", small.Bounds().Size(), large.Bounds().Size(), tt.small, tt.large)
			}
			if f.logs.Len() != 0 {
				t.Errorf("unexpected log output:\n%s", f.logs)
			}
		})
	}
}

func TestCoverFlattensTransparency(t *testing.T) {
	f := newCoverFixture(t)
	white, red := color.RGBA{255, 255, 255, 255}, color.RGBA{255, 0, 0, 255}
	images := []struct {
		page []byte
		want color.RGBA
	}{
		{coverPNG(t, 1000, 1000, color.Transparent), white},
		{coverPNG(t, 50, 50, color.Transparent), white}, // not resized
		{coverPNG(t, 1000, 1000, color.NRGBA{R: 255, A: 255}), red},
	}
	for _, img := range images {
		f.add(storage.BackendLocal, comicOf(t, img.page))
	}
	f.worker.runDue(t.Context())
	for i, img := range images {
		small, large := f.checkCover(t, int64(i+1), f.local)
		for _, cover := range []image.Image{small, large} {
			got := color.RGBAModel.Convert(cover.At(20, 20)).(color.RGBA)
			for c, d := range []int{int(got.R) - int(img.want.R), int(got.G) - int(img.want.G), int(got.B) - int(img.want.B)} {
				if d < -4 || d > 4 {
					t.Errorf("book %d: channel %d of %v is not near %v", i+1, c, got, img.want)
				}
			}
		}
	}
}

// A bad image gives up at once, stores nothing and does not stop the worker.
func TestCoverBadImages(t *testing.T) {
	image.RegisterFormat("coverpanic", "COVERPANIC",
		func(io.Reader) (image.Image, error) { panic("decoder bug") },
		func(io.Reader) (image.Config, error) { return image.Config{Width: 1, Height: 1}, nil })
	image.RegisterFormat("coverempty", "COVEREMPTY",
		func(io.Reader) (image.Image, error) { return image.NewGray(image.Rectangle{}), nil },
		func(io.Reader) (image.Config, error) { return image.Config{Width: 0, Height: 1}, nil })

	tests := []struct {
		name  string
		file  []byte
		cause string
	}{
		{"not a comic", []byte("PK broken"), "bad cover"},
		{"not an image", comicOf(t, []byte("<svg></svg>")), "unknown format"},
		{"truncated", comicOf(t, coverPNG(t, 700, 700, color.Black)[:200]), "decode cover"},
		{"too many pixels", comicOf(t, coverHugePNG(8000, 5001)), "too large"},
		{"overflowing size", comicOf(t, coverHugePNG(1<<31-1, 1<<31-1)), "png"},
		{"too tall", comicOf(t, coverHugePNG(10, 100_000)), "too large"},
		{"no pixels", comicOf(t, []byte("COVEREMPTY")), "no pixels"},
		{"panic", comicOf(t, []byte("COVERPANIC")), "decoder bug"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCoverFixture(t)
			f.add(storage.BackendLocal, tt.file)
			f.add(storage.BackendLocal, comicOf(t, coverPNG(t, 10, 10, color.Black)))
			f.worker.runDue(t.Context())
			f.checkCover(t, 2, f.local)
			if got := f.local.covers(); len(got) != 2 {
				t.Errorf("stored %q, want only the two of the good one", got)
			}
			r := f.catalog.row(1)
			if r.cover != "" || r.done || r.next != nil || r.job.Attempts != 1 || !strings.Contains(r.lastError, tt.cause) {
				t.Errorf("job = %+v, want it given up after one attempt because of %q", r, tt.cause)
			}
			if !strings.Contains(f.logs.String(), "gave up") || !strings.Contains(f.logs.String(), "book_id=1") {
				t.Errorf("the log does not mention the book:\n%s", f.logs)
			}
		})
	}
}

func TestCoverJobOfAFileWithoutCover(t *testing.T) {
	f := newCoverFixture(t)
	var empty bytes.Buffer
	if err := zip.NewWriter(&empty).Close(); err != nil {
		t.Fatal(err)
	}
	f.add(storage.BackendLocal, empty.Bytes())
	f.worker.runDue(t.Context())
	if r := f.catalog.row(1); !r.done || r.cover != "" || f.logs.Len() != 0 {
		t.Errorf("job = %+v, log %q; want it deleted in silence", r, f.logs)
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

// Whatever part of the storage or the database fails, the job is tried again later, and
// the files of the failed attempt are gone.
func TestCoverRetries(t *testing.T) {
	for name, fail := range map[string]func(f *coverFixture, on bool){
		"open":      func(f *coverFixture, on bool) { f.local.fail = map[bool]string{true: "books/"}[on] },
		"small Put": func(f *coverFixture, on bool) { f.local.fail = map[bool]string{true: "/300.jpg"}[on] },
		"large Put": func(f *coverFixture, on bool) { f.local.fail = map[bool]string{true: "/600.jpg"}[on] },
		"read": func(f *coverFixture, on bool) {
			f.local.readErr = map[bool]error{true: errors.New("storage is down")}[on]
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCoverFixture(t)
			f.add(storage.BackendLocal, comicOf(t, coverPNG(t, 10, 10, color.Black)))
			fail(f, true)
			for i, wait := range []time.Duration{time.Minute, 5 * time.Minute} {
				f.worker.runDue(t.Context())
				f.worker.runDue(t.Context()) // not due, so this does nothing
				r := f.catalog.row(1)
				if r.job.Attempts != i+1 || r.next == nil || !r.next.Equal(f.clock.Add(wait)) || !strings.Contains(r.lastError, "storage is down") {
					t.Fatalf("after failure %d: %+v, want another attempt in %v", i+1, r, wait)
				}
				if got := f.local.covers(); len(got) != 0 {
					t.Errorf("left %q", got)
				}
				f.clock = f.clock.Add(wait)
			}
			fail(f, false)
			f.worker.runDue(t.Context())
			f.checkCover(t, 1, f.local)
		})
	}
}

func TestCoverGivesUpAfterAllRetries(t *testing.T) {
	f := newCoverFixture(t)
	f.add(storage.BackendLocal, comicOf(t, coverPNG(t, 10, 10, color.Black)))
	f.local.fail = "books/"
	for range len(coverRetryWaits) {
		f.worker.runDue(t.Context())
		if f.catalog.row(1).next == nil {
			t.Fatal("gave up too early")
		}
		f.clock = f.clock.Add(24 * time.Hour)
	}
	f.worker.runDue(t.Context())
	if r := f.catalog.row(1); r.next != nil || r.job.Attempts != 6 {
		t.Errorf("job = %+v, want it given up after 6 attempts", r)
	}
}

// An image that crashes the server must not do so again right after the next start.
func TestCoverAttemptCountsBeforeItEnds(t *testing.T) {
	f := newCoverFixture(t)
	f.add(storage.BackendLocal, comicOf(t, coverPNG(t, 10, 10, color.Black)))
	var during coverRow
	f.catalog.onChange = func() { during = f.catalog.row(1) }
	f.worker.runDue(t.Context())
	if during.job.Attempts != 1 || during.next == nil || !during.next.After(f.clock) || during.lastError != coverInterrupted {
		t.Errorf("job while it runs = %+v, want one attempt and the next one later", during)
	}
}

// The commit can have worked, so the files stay for the book, or for the cleanup.
func TestCoverKeepsFilesAfterADatabaseError(t *testing.T) {
	f := newCoverFixture(t)
	f.add(storage.BackendLocal, comicOf(t, coverPNG(t, 10, 10, color.Black)))
	f.catalog.setErr = errors.New("connection lost")
	f.worker.runDue(t.Context())
	if got := f.local.covers(); len(got) != 2 {
		t.Errorf("covers = %q, want both kept", got)
	}
	if r := f.catalog.row(1); r.next == nil {
		t.Error("gave up")
	}
}

func TestCoverWorkerWithoutDatabase(t *testing.T) {
	f := newCoverFixture(t)
	f.catalog.nextErr = errors.New("database gone")
	f.worker.runDue(t.Context()) // returns, or it would log without end
	if !strings.Contains(f.logs.String(), "database gone") {
		t.Errorf("not logged:\n%s", f.logs)
	}
}

// SQLite gives the id of a deleted book to the next one. The covers of the deleted one
// must go, and the next one keep its own job.
func TestCoverOfABookDeletedMeanwhile(t *testing.T) {
	for name, change := range map[string]func(*coverCatalog){
		"deleted":  func(c *coverCatalog) { delete(c.rows, 1) },
		"replaced": func(c *coverCatalog) { c.rows[1] = &coverRow{job: api.CoverJob{BookID: 1, BookUID: "next"}} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newCoverFixture(t)
			f.add(storage.BackendLocal, comicOf(t, coverPNG(t, 10, 10, color.Black)))
			f.catalog.onChange = func() { change(f.catalog) }
			f.worker.runDue(t.Context())
			if got := f.local.covers(); len(got) != 0 {
				t.Errorf("left %q", got)
			}
			if r := f.catalog.rows[1]; r != nil && (r.cover != "" || r.done) {
				t.Errorf("next book = %+v, want it untouched", r)
			}
			if f.logs.Len() != 0 {
				t.Errorf("unexpected log output:\n%s", f.logs)
			}
		})
	}
}

// The file is read where it is, and the cover goes to the active backend.
func TestCoverBackends(t *testing.T) {
	f := newCoverFixture(t)
	page := comicOf(t, coverPNG(t, 10, 10, color.Black))
	f.add(storage.BackendS3, page)
	f.worker.runDue(t.Context())
	f.checkCover(t, 1, f.local)
	if err := f.stores.SetActive(storage.BackendS3); err != nil {
		t.Fatal(err)
	}
	f.add(storage.BackendLocal, page)
	f.worker.runDue(t.Context())
	f.checkCover(t, 2, f.s3)
	if a, b := f.catalog.row(1).backend, f.catalog.row(2).backend; a != storage.BackendLocal || b != storage.BackendS3 {
		t.Errorf("backends = %q, %q; want local, s3", a, b)
	}
	if left, err := os.ReadDir(f.tmp); err != nil || len(left) != 0 {
		t.Errorf("%d downloads left, %v", len(left), err)
	}
}

// Shutting down interrupts the job without counting the attempt, and the next start does it.
func TestCoverWorkerStops(t *testing.T) {
	f := newCoverFixture(t)
	f.add(storage.BackendLocal, comicOf(t, coverPNG(t, 10, 10, color.Black)))
	ctx, cancel := context.WithCancel(t.Context())
	f.local.onPut = cancel
	f.worker.Run(ctx) // returns
	if r := f.catalog.row(1); r.done || r.job.Attempts != 0 || r.next == nil || r.next.After(f.clock) || r.lastError != "" {
		t.Errorf("job = %+v, want it due and with no attempt", r)
	}
	if got := f.local.covers(); len(got) != 0 {
		t.Errorf("left %q", got)
	}
	f.local.onPut = nil
	f.worker.runDue(t.Context())
	f.checkCover(t, 1, f.local)
}

func TestCoverWorkerWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newCoverFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		var running sync.WaitGroup
		running.Go(func() { f.worker.Run(ctx) })
		add := func() int64 {
			synctest.Wait()
			f.catalog.mu.Lock()
			defer f.catalog.mu.Unlock()
			f.add(storage.BackendLocal, comicOf(t, coverPNG(t, 2, 2, color.Black)))
			return int64(len(f.catalog.rows))
		}
		first := add()
		f.worker.Wake()
		f.worker.Wake() // never waits
		synctest.Wait()
		f.checkCover(t, first, f.local)

		second := add()
		time.Sleep(coverCheckEvery) // nobody wakes it
		synctest.Wait()
		f.checkCover(t, second, f.local)
		cancel()
		running.Wait()
	})
}
