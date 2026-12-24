package settings

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/storage"
)

// addBook stores a book's file and its two covers in s, and records them on local.
func addBook(t *testing.T, e *testEnv, id int64, s storage.Storage) api.StoredFiles {
	t.Helper()
	f := api.StoredFiles{
		BookID: id, BookUID: "uid", StorageKey: bookKey(id), StorageBackend: api.BackendLocal,
		CoverKey: coverKey(id, 600), CoverBackend: api.BackendLocal,
	}
	put(t, s, f.StorageKey, "book "+f.StorageKey)
	put(t, s, coverKey(id, 300), "small cover")
	put(t, s, coverKey(id, 600), "large cover")
	e.catalog.add(f)
	return f
}

func bookKey(id int64) string { return "books/" + strconv.FormatInt(id, 10) + ".epub" }

func coverKey(id int64, width int) string {
	return "covers/" + strconv.FormatInt(id, 10) + "/" + strconv.Itoa(width) + ".jpg"
}

// checkOn fails unless the book's file and covers are all on target, and only
// there.
func checkOn(t *testing.T, e *testEnv, id int64, target string) {
	t.Helper()
	dst, src := storage.Storage(e.s3), storage.Storage(e.local)
	if target == storage.BackendLocal {
		dst, src = src, dst
	}
	f := e.catalog.get(t, id)
	if f.StorageBackend != target || f.CoverBackend != target {
		t.Errorf("book %d recorded on %s and %s, want %s", id, f.StorageBackend, f.CoverBackend, target)
	}
	for key, want := range map[string]string{
		bookKey(id): "book " + bookKey(id), coverKey(id, 300): "small cover", coverKey(id, 600): "large cover",
	} {
		if got := content(t, dst, key); got != want {
			t.Errorf("%s on %s = %q, want %q", key, target, got, want)
		}
		if content(t, src, key) != "" {
			t.Errorf("%s still on the source", key)
		}
	}
}

func startMove(t *testing.T, e *testEnv, target string) MoveStatus {
	t.Helper()
	if _, err := e.svc.StartMove(sudoContext(t), target); err != nil {
		t.Fatal(err)
	}
	return waitMove(t, e.svc.mover)
}

func TestMoveBothWays(t *testing.T) {
	e := newTestEnv(t)
	e.svc.mover.batch = 2 // more than one batch
	for id := int64(1); id <= 3; id++ {
		addBook(t, e, id, e.local)
	}
	e.catalog.add(api.StoredFiles{BookID: 4, StorageKey: bookKey(4), StorageBackend: api.BackendLocal}) // no cover
	put(t, e.local, bookKey(4), "book "+bookKey(4))
	e.configureS3(t, true)

	got := startMove(t, e, storage.BackendS3)
	if got.State != MoveDone || got.Total != 4 || got.Moved != 4 || got.Failed != 0 || got.FinishedAt == nil {
		t.Errorf("status = %+v, want 4 moved", got)
	}
	for id := int64(1); id <= 3; id++ {
		checkOn(t, e, id, storage.BackendS3)
	}
	if f := e.catalog.get(t, 4); f.StorageBackend != api.BackendS3 || content(t, e.s3, bookKey(4)) == "" {
		t.Errorf("book without cover: %+v", f)
	}

	e.configureS3(t, false)
	got = startMove(t, e, storage.BackendLocal)
	if got.State != MoveDone || got.Total != 4 || got.Moved != 4 {
		t.Errorf("status back = %+v, want 4 moved", got)
	}
	for id := int64(1); id <= 3; id++ {
		checkOn(t, e, id, storage.BackendLocal)
	}

	// Nothing left to move.
	if got := startMove(t, e, storage.BackendLocal); got.State != MoveDone || got.Total != 0 || got.Moved != 0 {
		t.Errorf("status of an empty move = %+v", got)
	}
}

func TestMoveOnlyWhatIsElsewhere(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, true)
	// The file is on S3 already; only the cover moves.
	f := addBook(t, e, 1, e.local)
	put(t, e.s3, f.StorageKey, "book "+f.StorageKey)
	if err := e.local.Delete(t.Context(), f.StorageKey); err != nil {
		t.Fatal(err)
	}
	f.StorageBackend = api.BackendS3
	e.catalog.add(f)
	if got := startMove(t, e, storage.BackendS3); got.Moved != 1 || got.Failed != 0 {
		t.Errorf("status = %+v", got)
	}
	checkOn(t, e, 1, storage.BackendS3)
}

func TestMoveMissingFiles(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, true)
	// Book 1 has no file anywhere, as a book a client created.
	e.catalog.add(api.StoredFiles{BookID: 1, StorageKey: "nowhere.epub", StorageBackend: api.BackendLocal})
	// Book 2 was copied but not recorded, by a move that stopped.
	addBook(t, e, 2, e.s3)
	// Book 3 has only its large cover.
	addBook(t, e, 3, e.local)
	if err := e.local.Delete(t.Context(), coverKey(3, 300)); err != nil {
		t.Fatal(err)
	}

	got := startMove(t, e, storage.BackendS3)
	if got.State != MoveDone || got.Moved != 2 || got.Failed != 1 || !strings.Contains(got.LastError, "nowhere.epub") ||
		!strings.Contains(got.LastError, "book 1") {
		t.Errorf("status = %+v, want book 1 failed", got)
	}
	if f := e.catalog.get(t, 1); f.StorageBackend != api.BackendLocal {
		t.Errorf("book 1 recorded on %s", f.StorageBackend)
	}
	checkOn(t, e, 2, storage.BackendS3)
	if f := e.catalog.get(t, 3); f.CoverBackend != api.BackendS3 || content(t, e.s3, coverKey(3, 600)) != "large cover" {
		t.Errorf("book 3: %+v", f)
	}
}

func TestMoveUnknownSource(t *testing.T) {
	e := newTestEnv(t)
	// Recorded on S3, which is not configured.
	e.catalog.add(api.StoredFiles{BookID: 1, StorageKey: "a.epub", StorageBackend: api.BackendS3})
	got := startMove(t, e, storage.BackendLocal)
	if got.Failed != 1 || !strings.Contains(got.LastError, "not configured") {
		t.Errorf("status = %+v", got)
	}
}

func TestMoveVerifiesCopy(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, true)
	addBook(t, e, 1, e.local)
	if err := e.registry.Set(storage.BackendS3, corruptStorage{e.s3}); err != nil {
		t.Fatal(err)
	}
	got := startMove(t, e, storage.BackendS3)
	if got.Failed != 1 || !strings.Contains(got.LastError, "SHA-256") {
		t.Errorf("status = %+v, want a hash mismatch", got)
	}
	f := e.catalog.get(t, 1)
	if f.StorageBackend != api.BackendLocal || content(t, e.local, f.StorageKey) == "" {
		t.Errorf("file not kept on local: %+v", f)
	}
}

// The next book with the id of a deleted one has another key. The move must leave it
// alone and keep every file.
func TestMoveFileChangedMeanwhile(t *testing.T) {
	for _, target := range []string{storage.BackendS3, storage.BackendLocal} {
		t.Run("to "+target, func(t *testing.T) {
			e, src, dst := newMoveEnv(t, target)
			next := api.StoredFiles{BookID: 1, BookUID: "next", StorageKey: "books/next.epub", StorageBackend: other(target)}
			put(t, src, next.StorageKey, "next")
			e.catalog.beforeMove = func(int64, string) { e.catalog.add(next) }

			checkChanged(t, startMove(t, e, target))
			if f := e.catalog.get(t, 1); f != next {
				t.Errorf("recorded %+v, want %+v", f, next)
			}
			checkKept(t, src, next.StorageKey, bookKey(1), coverKey(1, 600))
			checkKept(t, dst, bookKey(1))
		})
	}
}

// The same for a cover that was made again.
func TestMoveCoverChangedMeanwhile(t *testing.T) {
	for _, target := range []string{storage.BackendS3, storage.BackendLocal} {
		t.Run("to "+target, func(t *testing.T) {
			e, src, dst := newMoveEnv(t, target)
			e.catalog.beforeMove = func(id int64, key string) {
				if key == coverKey(1, 600) {
					_ = e.catalog.SetCover(t.Context(), id, "uid", "covers/uid/600.jpg", other(target))
				}
			}
			checkChanged(t, startMove(t, e, target))
			f := e.catalog.get(t, 1)
			if f.StorageBackend != target || f.CoverBackend != other(target) || f.CoverKey != "covers/uid/600.jpg" {
				t.Errorf("recorded %+v, want only the file moved", f)
			}
			checkKept(t, src, coverKey(1, 300), coverKey(1, 600))
			checkKept(t, dst, coverKey(1, 300), coverKey(1, 600))
		})
	}
}

// checkChanged checks the status of a move whose only book changed meanwhile.
func checkChanged(t *testing.T, got MoveStatus) {
	t.Helper()
	if got.State != MoveDone || got.Moved != 0 || got.Failed != 1 || !strings.Contains(got.LastError, "changed while it was moved") {
		t.Errorf("status = %+v, want 1 failed", got)
	}
}

func checkKept(t *testing.T, s storage.Storage, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if content(t, s, key) == "" {
			t.Errorf("%s was deleted", key)
		}
	}
}

func other(backend string) string {
	if backend == storage.BackendS3 {
		return storage.BackendLocal
	}
	return storage.BackendS3
}

// newMoveEnv returns an environment with the book 1 on the backend that is not target,
// and both storages.
func newMoveEnv(t *testing.T, target string) (e *testEnv, src, dst storage.Storage) {
	t.Helper()
	e = newTestEnv(t)
	e.configureS3(t, target == storage.BackendS3)
	src, dst = e.local, e.s3
	if target == storage.BackendLocal {
		src, dst = dst, src
	}
	f := addBook(t, e, 1, src)
	f.StorageBackend, f.CoverBackend = other(target), other(target)
	e.catalog.add(f)
	return e, src, dst
}

func TestMoveBookDeletedMeanwhile(t *testing.T) {
	for name, at := range map[string]string{"file": bookKey(1), "cover": coverKey(1, 600)} {
		t.Run(name, func(t *testing.T) {
			e := newTestEnv(t)
			e.configureS3(t, true)
			addBook(t, e, 1, e.local)
			addBook(t, e, 2, e.local)
			e.catalog.beforeMove = func(_ int64, key string) {
				if key == at {
					e.catalog.remove(1)
				}
			}
			got := startMove(t, e, storage.BackendS3)
			if got.Total != 2 || got.Moved != 1 || got.Failed != 0 {
				t.Errorf("status = %+v, want book 2 moved and book 1 in neither count", got)
			}
			// Nothing else can use the key of a cover, but a book imported again has
			// the key of its file.
			if content(t, e.s3, coverKey(1, 300))+content(t, e.s3, coverKey(1, 600)) != "" {
				t.Error("the copies of the cover were kept")
			}
			if content(t, e.s3, bookKey(1)) == "" {
				t.Error("the copy of the file was deleted")
			}
			checkOn(t, e, 2, storage.BackendS3)
		})
	}
}

func TestMoveListFails(t *testing.T) {
	e := newTestEnv(t)
	e.catalog.listErr = errors.New("database gone")
	got := startMove(t, e, storage.BackendLocal)
	if got.State != MoveFailed || !strings.Contains(got.LastError, "database gone") {
		t.Errorf("status = %+v", got)
	}
}

// startGated starts a move to s3 that blocks on the Put of book 2's file.
func startGated(t *testing.T, e *testEnv) *gatedStorage {
	t.Helper()
	gated := &gatedStorage{Storage: e.s3, key: bookKey(2), entered: make(chan struct{}), gate: make(chan struct{})}
	if err := e.registry.Set(storage.BackendS3, gated); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StartMove(sudoContext(t), storage.BackendS3); err != nil {
		t.Fatal(err)
	}
	<-gated.entered
	return gated
}

func TestMoveCancelAndResume(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, true)
	for id := int64(1); id <= 3; id++ {
		addBook(t, e, id, e.local)
	}
	gated := startGated(t, e)

	// One at a time, and the settings stay.
	if _, err := e.svc.StartMove(sudoContext(t), storage.BackendS3); !errors.Is(err, ErrMoveRunning) {
		t.Errorf("second move: %v, want ErrMoveRunning", err)
	}
	if _, err := e.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendLocal}); !errors.Is(err, ErrMoveRunning) {
		t.Errorf("update during a move: %v, want ErrMoveRunning", err)
	}
	if got := e.svc.MoveStatus(); got.State != MoveRunning || got.Total != 3 {
		t.Errorf("status while running = %+v", got)
	}

	got, err := e.svc.CancelMove(sudoContext(t))
	if err != nil {
		t.Fatal(err)
	}
	if got.State != MoveCancelled || got.Moved != 1 || got.Failed != 0 {
		t.Errorf("status = %+v, want cancelled after book 1", got)
	}
	checkOn(t, e, 1, storage.BackendS3)
	for _, id := range []int64{2, 3} {
		if f := e.catalog.get(t, id); f.StorageBackend != api.BackendLocal || content(t, e.local, f.StorageKey) == "" {
			t.Errorf("book %d: %+v, want it still on local", id, f)
		}
	}

	close(gated.gate)
	got = startMove(t, e, storage.BackendS3)
	if got.State != MoveDone || got.Total != 2 || got.Moved != 2 {
		t.Errorf("resumed status = %+v", got)
	}
	for id := int64(1); id <= 3; id++ {
		checkOn(t, e, id, storage.BackendS3)
	}
}

func TestMoverStop(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, true)
	addBook(t, e, 1, e.local)
	addBook(t, e, 2, e.local)
	startGated(t, e)

	done := make(chan struct{})
	runCtx, stopRun := context.WithCancel(t.Context())
	go func() {
		e.svc.Run(runCtx, fixedOptions{})
		close(done)
	}()
	stopRun()
	<-done
	if got := e.svc.MoveStatus(); got.State != MoveCancelled {
		t.Errorf("status after Stop = %+v", got)
	}
	if _, err := e.svc.StartMove(sudoContext(t), storage.BackendS3); !errors.Is(err, ErrMoverStopped) {
		t.Errorf("start after Stop: %v, want ErrMoverStopped", err)
	}
	e.svc.mover.Stop() // again
}

func TestCoverObjects(t *testing.T) {
	got := coverObjects("covers/7/600.jpg")
	if len(got) != 2 || got[0] != (object{key: "covers/7/600.jpg", required: true}) || got[1].key != "covers/7/300.jpg" || got[1].required {
		t.Errorf("objects = %+v", got)
	}
	// A cover key the ingest module did not make has no other widths.
	if got := coverObjects("custom.jpg"); len(got) != 1 {
		t.Errorf("objects = %+v", got)
	}
}
