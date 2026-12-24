package ingest

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"go-museion/internal/platform/apitest"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/storage"
)

// fullDisk is a disk with no room for anything, on a system that tells its free space.
func fullDisk(t *testing.T) *limit.Disk {
	t.Helper()
	d := limit.NewDisk(t.TempDir(), math.MaxInt64/2)
	if release, err := d.Reserve(1); err == nil {
		release()
		t.Skip("this system does not tell its free space")
	}
	return d
}

func TestUploadWithoutFreeDisk(t *testing.T) {
	f := newFixture(t)
	f.svc.opts.Disk = fullDisk(t)
	status, got := f.upload(t, formPart{"file", "a.cbz", comicFile(t, "")})
	if status != http.StatusInsufficientStorage || got.Error != resultDiskFull {
		t.Errorf("upload = %d %+v, want 507", status, got)
	}
	if f.catalog.count() != 0 || len(f.store.keys()) != 0 {
		t.Error("something was added")
	}
	f.checkNoTemp(t)
}

func TestUploadToAFullLibrary(t *testing.T) {
	f := newFixture(t)
	first, second := comicFile(t, ""), comicFile(t, "<Title>Two</Title>")
	f.svc.opts.MaxLibraryBytes = int64(len(first))
	if status, got := f.upload(t, formPart{"file", "a.cbz", first}); status != http.StatusCreated {
		t.Fatalf("first upload = %d %+v, want it to fit exactly", status, got)
	}
	status, got := f.upload(t, formPart{"file", "b.cbz", second})
	if status != http.StatusInsufficientStorage || got.Error != resultLibraryFull {
		t.Errorf("second upload = %d %+v, want 507", status, got)
	}
	if status, got := f.upload(t, formPart{"file", "a.cbz", first}); status != http.StatusCreated || got.Results[0].Error != resultDuplicate {
		t.Errorf("first upload again = %d %+v, want a duplicate", status, got)
	}
	if n := len(f.store.keys()); n != 1 {
		t.Errorf("%d files stored, want 1", n)
	}
	f.checkNoTemp(t)
	f.catalog.lookupErr = errors.New("database gone")
	if err := f.svc.checkRoom(t.Context(), 1); !errors.Is(err, f.catalog.lookupErr) {
		t.Errorf("checkRoom = %v, want the cause", err)
	}
}

func TestScanStopsWithoutRoom(t *testing.T) {
	for name, tt := range map[string]struct {
		fill func(f *fixture)
		want error
	}{
		"disk":    {func(f *fixture) { f.svc.opts.Disk = fullDisk(t) }, limit.ErrDiskFull},
		"library": {func(f *fixture) { f.svc.opts.MaxLibraryBytes = 1 }, ErrLibraryFull},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			tt.fill(f)
			dir := t.TempDir()
			for _, title := range []string{"One", "Two"} {
				if err := os.WriteFile(filepath.Join(dir, title+".cbz"), comicFile(t, "<Title>"+title+"</Title>"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			rec := apitest.Serve(t, f.mux(dir), httptest.NewRequestWithContext(t.Context(), "POST", "/library/scan", nil))
			if rec.Code != http.StatusInsufficientStorage {
				t.Errorf("scan = %d %s, want 507", rec.Code, rec.Body)
			}
			var res ScanResult
			err := (&Scanner{svc: f.svc, log: f.svc.log, stopped: make(chan struct{})}).walk(t.Context(), &res, dir)
			if !errors.Is(err, tt.want) || res.Failed != 1 {
				t.Errorf("walk = %v with %+v, want it to stop at the first file", err, res)
			}
			f.checkNoTemp(t)
		})
	}
}

// Running out of room is not a failure of the server, whichever way the file came.
func TestNoRoomIsNotCountedAsFailed(t *testing.T) {
	fills := map[string]func(t *testing.T, f *fixture){
		"disk":    func(t *testing.T, f *fixture) { f.svc.opts.Disk = fullDisk(t) },
		"library": func(_ *testing.T, f *fixture) { f.svc.opts.MaxLibraryBytes = 1 },
	}
	adds := map[string]func(t *testing.T, f *fixture){
		sourceUpload: func(t *testing.T, f *fixture) { f.upload(t, formPart{"file", "a.cbz", comicFile(t, "")}) },
		sourceScan: func(t *testing.T, f *fixture) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a.cbz"), comicFile(t, ""), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := NewScanner(f.svc, []string{dir}, f.svc.log).Scan(t.Context()); !noRoom(err) {
				t.Errorf("scan = %v, want no room", err)
			}
		},
	}
	for full, fill := range fills {
		for source, add := range adds {
			t.Run(source+" to a full "+full, func(t *testing.T) {
				f := newFixture(t)
				var got []string
				f.svc.opts.OnImport = func(source, result string) { got = append(got, source+" "+result) }
				fill(t, f)
				add(t, f)
				if want := []string{source + " no_room"}; !slices.Equal(got, want) {
					t.Errorf("counted %q, want %q", got, want)
				}
			})
		}
	}
}

// The reservation is the temporary file and, with local storage active, the stored one.
func TestSourceMaxSize(t *testing.T) {
	for _, tt := range []struct {
		src  Source
		want int64
	}{
		{Source{Size: 5, AtMost: 7}, 5},
		{Source{AtMost: 7}, 7},
		{Source{AtMost: 700}, 100},
		{Source{AtMost: -1}, 100}, // a body of unknown length
		{Source{}, 100},
	} {
		if got := tt.src.maxSize(100); got != tt.want {
			t.Errorf("maxSize of %+v = %d, want %d", tt.src, got, tt.want)
		}
	}
}

func TestCoverDownloadWithoutFreeDisk(t *testing.T) {
	f := newCoverFixture(t)
	f.worker.disk = fullDisk(t)
	f.add(storage.BackendS3, comicOf(t, nil))
	f.worker.runDue(t.Context())
	if r := f.catalog.row(1); r.next == nil || r.job.Attempts != 1 {
		t.Errorf("job = %+v, want another attempt later", r)
	}
}

// slowUpload is an upload over a real connection that stops halfway.
type slowUpload struct {
	cancel context.CancelFunc
	body   *io.PipeWriter
	rest   []byte
	status chan int // 0 if the client got no answer
}

func startSlowUpload(t *testing.T, url string) *slowUpload {
	t.Helper()
	contentType, body := form(t, formPart{"file", "a.cbz", comicFile(t, "")})
	data := body.Bytes()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	pr, pw := io.Pipe()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/library/books/upload", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	u := &slowUpload{cancel: cancel, body: pw, rest: data[len(data)/2:], status: make(chan int, 1)}
	go func() {
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			u.status <- 0
			return
		}
		_ = res.Body.Close()
		u.status <- res.StatusCode
	}()
	if _, err := pw.Write(data[:len(data)/2]); err != nil {
		t.Fatal(err)
	}
	return u
}

// finish sends the rest.
func (u *slowUpload) finish(t *testing.T) {
	t.Helper()
	if _, err := u.body.Write(u.rest); err != nil {
		t.Fatal(err)
	}
	_ = u.body.Close()
	if got := <-u.status; got != http.StatusCreated {
		t.Errorf("first upload = %d, want 201", got)
	}
}

// disconnect goes away.
func (u *slowUpload) disconnect(*testing.T) {
	u.cancel()
	_ = u.body.CloseWithError(context.Canceled) // the client waits for its body
	<-u.status
}

// With one slot, a second upload is refused before its body is read, and works once the
// first one ends, also if that client goes away.
func TestUploadsAtOnce(t *testing.T) {
	for name, end := range map[string]func(*slowUpload, *testing.T){
		"finishes": (*slowUpload).finish, "disconnects": (*slowUpload).disconnect,
	} {
		t.Run("first "+name, func(t *testing.T) {
			f := newFixture(t)
			// The wait is for the first upload: free takes the slot for a moment.
			f.svc.opts.Uploads = limit.New(1, 100*time.Millisecond)
			srv := httptest.NewServer(f.mux())
			t.Cleanup(srv.Close) // not deferred: it waits for the first upload, which a cleanup ends
			first := startSlowUpload(t, srv.URL)
			waitFor(t, func() bool { return !free(f.svc.opts.Uploads) })

			read := &readCounter{}
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/library/books/upload", read)
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			f.mux().ServeHTTP(rec, req)
			apitest.Check(t, req, nil, rec)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "30" || read.n != 0 {
				t.Errorf("second upload = %d, Retry-After %q, after %d reads; want 503, 30 and none", rec.Code, rec.Header().Get("Retry-After"), read.n)
			}

			end(first, t)
			waitFor(t, func() bool { return free(f.svc.opts.Uploads) })
			if status, _ := f.upload(t, formPart{"file", "a.cbz", comicFile(t, "")}); status != http.StatusCreated {
				t.Errorf("after the first upload ended: %d, want 201", status)
			}
			f.checkNoTemp(t)
		})
	}
}

type readCounter struct{ n int }

func (r *readCounter) Read([]byte) (int, error) { r.n++; return 0, io.EOF }

// free reports whether l has a free slot.
func free(l *limit.Limiter) bool {
	release, err := l.Acquire(context.Background())
	if err != nil {
		return false
	}
	release()
	return true
}

func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it did not happen")
		}
	}
}
