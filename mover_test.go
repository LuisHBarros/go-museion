package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go-museion/internal/modules/ingest"
	"go-museion/internal/modules/library"
	"go-museion/internal/modules/library/api"
	"go-museion/internal/modules/settings"
	"go-museion/internal/platform/db/dbtest"
	"go-museion/internal/platform/storage"
)

// hookStorage calls hook once, right after the first Put of a key with the prefix, and
// beforeDelete once, right before the first Delete.
type hookStorage struct {
	storage.Storage
	prefix string
	called atomic.Bool // not a sync.Once: hook can Put here too
	hook   func()

	deleted      atomic.Bool
	beforeDelete func()
}

func (h *hookStorage) Delete(ctx context.Context, key string) error {
	if h.beforeDelete != nil && h.deleted.CompareAndSwap(false, true) {
		h.beforeDelete()
	}
	return h.Storage.Delete(ctx, key)
}

func (h *hookStorage) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	err := h.Storage.Put(ctx, key, r, size)
	if h.hook != nil && strings.HasPrefix(key, h.prefix) && h.called.CompareAndSwap(false, true) {
		h.hook()
	}
	return err
}

// moveTest moves files between two folders, one of them as the S3 backend, with the
// real library on SQLite.
type moveTest struct {
	t          *testing.T
	lib        *library.Service
	server     *testServer
	registry   *storage.Registry
	from, to   string
	hookSource *hookStorage
	hookTarget *hookStorage
}

func newMoveTest(t *testing.T, from, to string) *moveTest {
	t.Helper()
	s := newTestServer(t)
	s.stop()
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s3, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stores := map[string]storage.Storage{storage.BackendLocal: local, storage.BackendS3: s3}
	source, target := &hookStorage{Storage: stores[from]}, &hookStorage{Storage: stores[to]}
	stores[from], stores[to] = source, target
	registry := storage.NewRegistry(stores[storage.BackendLocal])
	if err := registry.Set(storage.BackendS3, stores[storage.BackendS3]); err != nil {
		t.Fatal(err)
	}
	return &moveTest{
		t: t, lib: library.NewService(s.conn, s.dialect, registry, slog.New(slog.DiscardHandler)), server: s,
		registry: registry, from: from, to: to, hookSource: source, hookTarget: target,
	}
}

func (m *moveTest) put(backend, key, content string) {
	m.t.Helper()
	store, err := m.registry.Get(backend)
	if err != nil {
		m.t.Fatal(err)
	}
	if err := store.Put(m.t.Context(), key, strings.NewReader(content), int64(len(content))); err != nil {
		m.t.Error(err)
	}
}

// add imports a book whose file, on this backend, has the content, and gives it a
// cover there. The key comes from the content, as in the ingest module.
func (m *moveTest) add(backend, content string) (id int64) {
	m.t.Helper()
	return m.addAt(backend, "books/"+content+".epub", content)
}

// addAt is add for a file under this key, whatever its content.
func (m *moveTest) addAt(backend, key, content string) (id int64) {
	m.t.Helper()
	m.put(backend, key, content)
	id, uid, err := m.lib.ImportBook(m.t.Context(), api.BookDraft{
		Title: content, Format: "epub", StorageKey: key, StorageBackend: backend, SHA256: content,
	})
	if err != nil {
		m.t.Error(err)
		return 0
	}
	for _, width := range []string{"300", "600"} {
		m.put(backend, "covers/"+uid+"/"+width+".jpg", "cover of "+content)
	}
	if err := m.lib.SetCover(m.t.Context(), id, uid, "covers/"+uid+"/600.jpg", backend); err != nil {
		m.t.Error(err)
	}
	return id
}

func (m *moveTest) remove(id int64) {
	m.t.Helper()
	if err := m.lib.Books.Delete(m.t.Context(), id); err != nil {
		m.t.Error(err)
	}
}

// run moves everything to the target while hook runs after the first copy of a key
// with this prefix, and returns the status of the move.
func (m *moveTest) run(prefix string, hook func()) settings.MoveStatus {
	m.t.Helper()
	m.hookTarget.prefix, m.hookTarget.hook = prefix, hook
	mover := settings.NewMover(m.registry, m.lib, slog.New(slog.DiscardHandler))
	if _, err := mover.Start(m.t.Context(), m.to, func() error { return nil }); err != nil {
		m.t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); mover.Running(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			m.t.Fatal("the move did not end")
		}
	}
	return mover.Status()
}

// opens checks that the file and both covers of the book can be read, wherever they
// are recorded.
func (m *moveTest) opens(id int64, content string) {
	m.t.Helper()
	read := func(what, want string, open func() (io.ReadSeekCloser, library.FileInfo, error)) {
		m.t.Helper()
		f, _, err := open()
		if err != nil {
			m.t.Errorf("%s of book %d: %v", what, id, err)
			return
		}
		defer func() { _ = f.Close() }()
		if got, err := io.ReadAll(f); err != nil || string(got) != want {
			m.t.Errorf("%s of book %d = %q, %v; want %q", what, id, got, err, want)
		}
	}
	read("file", content, func() (io.ReadSeekCloser, library.FileInfo, error) { return m.lib.OpenFile(m.t.Context(), id) })
	for _, width := range []int{api.CoverSmallWidth, api.CoverLargeWidth} {
		read("cover", "cover of "+content, func() (io.ReadSeekCloser, library.FileInfo, error) {
			return m.lib.OpenCover(m.t.Context(), id, width)
		})
	}
}

// moveDirections are the source and the target of a move.
var moveDirections = map[string][2]string{
	"to s3":    {storage.BackendLocal, storage.BackendS3},
	"to local": {storage.BackendS3, storage.BackendLocal},
}

// Whatever happens to a book while its files move, no book ends up without them.
func TestMoveWhileBooksChange(t *testing.T) {
	for name, d := range moveDirections {
		for _, prefix := range []string{"books/", "covers/"} {
			t.Run(name+" id reused while copying "+prefix, func(t *testing.T) {
				dbtest.SQLiteOnly(t, "only SQLite gives the id of a deleted row to the next one")
				m := newMoveTest(t, d[0], d[1])
				first, last := m.add(m.from, "first"), m.add(m.from, "last")
				var next int64
				got := m.run(prefix, func() {
					m.remove(last)
					// The import started before the active backend changed.
					next = m.add(m.from, "next")
				})
				if next != last {
					t.Fatalf("next book has id %d, want %d", next, last)
				}
				if got.State != settings.MoveDone {
					t.Errorf("status = %+v", got)
				}
				m.opens(first, "first")
				m.opens(next, "next")
			})
			t.Run(name+" same file imported again while copying "+prefix, func(t *testing.T) {
				m := newMoveTest(t, d[0], d[1])
				first, last := m.add(m.from, "first"), m.add(m.from, "last")
				var again int64
				m.run(prefix, func() {
					m.remove(first)
					again = m.add(m.to, "first")
				})
				if again == first {
					t.Fatal("the id was reused")
				}
				m.opens(last, "last")
				m.opens(again, "first")
			})
		}
	}
}

// The next book can have the id, the key and the backend of the deleted one: a manual
// entry with a new file, or the same file imported again. It is still another book.
func TestMoveLeavesTheNextBookWithTheSameKey(t *testing.T) {
	dbtest.SQLiteOnly(t, "only SQLite gives the id of a deleted row to the next one")
	for name, d := range moveDirections {
		for _, content := range []string{"new", "old"} {
			t.Run(name+" "+content+" content", func(t *testing.T) {
				newMoveTest(t, d[0], d[1]).replaceDuringMove(content)
			})
		}
	}
}

// replaceDuringMove moves a book that another one, whose file has the content, replaces
// after the copy, and checks that the move left the new one where it was.
func (m *moveTest) replaceDuringMove(content string) {
	m.t.Helper()
	const key = "manual/book.epub"
	old := m.addAt(m.from, key, "old")
	var next int64
	got := m.run("manual/", func() {
		m.remove(old)
		next = m.addAt(m.from, key, content)
	})
	if next != old {
		m.t.Fatalf("next book has id %d, want %d", next, old)
	}
	if got.Moved != 0 || got.Failed != 1 || !strings.Contains(got.LastError, "changed while it was moved") {
		m.t.Errorf("status = %+v, want 1 failed", got)
	}
	files, err := m.lib.BookFiles(m.t.Context(), next)
	if err != nil || files.StorageBackend != m.from || files.CoverBackend != m.from {
		m.t.Errorf("files = %+v, %v; want them still on %s", files, err, m.from)
	}
	m.opens(next, content)
}

type noCovers struct{}

func (noCovers) Wake() {}

// importer returns a function that imports the file into the backend the move starts from,
// as an upload does.
func (m *moveTest) importer(data []byte) func() (int64, error) {
	m.t.Helper()
	if err := m.registry.SetActive(m.from); err != nil {
		m.t.Fatal(err)
	}
	options, err := settings.NewServerOptions(m.t.Context(), m.server.conn, m.server.dialect, settings.EnvDefaults{UploadMaxMB: 1})
	if err != nil {
		m.t.Fatal(err)
	}
	svc, err := ingest.NewService(m.registry, m.lib, noCovers{}, options,
		ingest.Options{TempDir: m.t.TempDir()}, slog.New(slog.DiscardHandler))
	if err != nil {
		m.t.Fatal(err)
	}
	return func() (int64, error) {
		return svc.Ingest(m.t.Context(), ingest.Source{Name: "hobbit.epub", Reader: bytes.NewReader(data)}, nil)
	}
}

// Once the move is recorded, the book can be deleted and its file imported again where
// it was, under the same key. The move must not delete that new copy.
func TestMoveKeepsAFileImportedAgain(t *testing.T) {
	for name, d := range moveDirections {
		t.Run(name, func(t *testing.T) { newMoveTest(t, d[0], d[1]).importDuringDelete(testEPUB(t)) })
	}
}

// importDuringDelete imports data again while the move deletes the old copy of it, and
// checks that the new book can be read.
func (m *moveTest) importDuringDelete(data []byte) {
	m.t.Helper()
	importFile := m.importer(data)
	first, err := importFile()
	if err != nil {
		m.t.Fatal(err)
	}
	var again int64
	var againErr error
	imported := make(chan struct{})
	m.hookSource.beforeDelete = func() {
		go func() {
			defer close(imported)
			m.remove(first) // waits, too
			again, againErr = importFile()
		}()
		select {
		case <-imported: // nothing kept it from storing the file that is deleted next
		case <-time.After(200 * time.Millisecond):
		}
	}
	// Where ids are not reused, the move can reach the new book too, and move it.
	if got := m.run("", nil); got.State != settings.MoveDone || got.Failed != 0 || got.Moved < 1 || got.Moved > 2 {
		m.t.Fatalf("status = %+v, want done with 1 or 2 moved", got)
	}
	<-imported
	if againErr != nil {
		m.t.Fatal(againErr)
	}
	f, info, err := m.lib.OpenFile(m.t.Context(), again)
	if err != nil {
		m.t.Fatalf("the file imported again: %v", err)
	}
	defer func() { _ = f.Close() }()
	if info.Size != int64(len(data)) {
		m.t.Errorf("%d bytes, want %d", info.Size, len(data))
	}
}
