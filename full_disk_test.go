package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	authapi "go-museion/internal/modules/auth/api"
	"go-museion/internal/modules/ingest"
	"go-museion/internal/modules/library/api"
	"go-museion/internal/modules/settings"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/storage"
)

// syncBuffer is a log that a background job writes while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fullDiskIngest returns an ingest service whose disk is full.
func fullDiskIngest(t *testing.T, m *moveTest, full *limit.Disk) *ingest.Service {
	t.Helper()
	options, err := settings.NewServerOptions(t.Context(), m.server.conn, m.server.dialect, settings.EnvDefaults{UploadMaxMB: 1})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := ingest.NewService(m.registry, m.lib, noCovers{}, options,
		ingest.Options{TempDir: t.TempDir(), Disk: full}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// waitFor waits until done reports true.
func waitFor(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it did not end")
		}
	}
}

func uploadToFullDisk(t *testing.T, m *moveTest, full *limit.Disk) {
	t.Helper()
	source := ingest.Source{Name: "hobbit.epub", Reader: bytes.NewReader(testEPUB(t))}
	if _, err := fullDiskIngest(t, m, full).Ingest(t.Context(), source, nil); !errors.Is(err, limit.ErrDiskFull) {
		t.Errorf("Ingest = %v, want ErrDiskFull", err)
	}
}

func scanToFullDisk(t *testing.T, m *moveTest, full *limit.Disk) {
	t.Helper()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "hobbit.epub"), testEPUB(t), 0o600); err != nil {
		t.Fatal(err)
	}
	scanner := ingest.NewScanner(fullDiskIngest(t, m, full), []string{folder}, slog.New(slog.DiscardHandler))
	if _, err := scanner.Scan(t.Context()); !errors.Is(err, limit.ErrDiskFull) {
		t.Errorf("Scan = %v, want ErrDiskFull", err)
	}
}

func coverOnFullDisk(t *testing.T, m *moveTest, full *limit.Disk) {
	t.Helper()
	m.put(storage.BackendS3, "books/remote.epub", "remote")
	if _, _, err := m.lib.ImportBook(t.Context(), api.BookDraft{
		Title: "remote", Format: "epub", StorageKey: "books/remote.epub", StorageBackend: storage.BackendS3, SHA256: "remote", HasCover: true,
	}); err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	var log syncBuffer
	worker := ingest.NewCoverWorker(m.registry, m.lib, tmp, full, slog.New(slog.NewTextHandler(&log, nil)))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); worker.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitFor(t, func() bool { return strings.Contains(log.String(), "not enough free disk") })
	if n := countFiles(t, tmp); n != 0 {
		t.Errorf("%d temporary files", n)
	}
}

func moveToFullDisk(t *testing.T, m *moveTest, full *limit.Disk) {
	t.Helper()
	m.add(storage.BackendS3, "first")
	m.add(storage.BackendS3, "second")
	sudo := authapi.WithPrincipal(t.Context(), authapi.Principal{UserID: 1, Username: "root", Role: authapi.RoleSudo})
	svc := settings.NewService(m.server.conn, m.server.dialect, m.registry, m.lib, full, slog.New(slog.DiscardHandler))
	if _, err := svc.StartMove(sudo, storage.BackendLocal); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return svc.MoveStatus().State != settings.MoveRunning })
	// It stops at the first book: the others would not fit either.
	got := svc.MoveStatus()
	if got.State != settings.MoveFailed || got.Moved != 0 || got.Failed != 1 || !strings.Contains(got.LastError, "not enough free disk") {
		t.Errorf("status = %+v, want it failed", got)
	}
}

// Each way to write to the disk of the server refuses a full one, and leaves no file. A
// new way to write belongs in this table.
func TestNothingIsWrittenToAFullDisk(t *testing.T) {
	cases := map[string]func(*testing.T, *moveTest, *limit.Disk){
		"upload":         uploadToFullDisk,
		"scan":           scanToFullDisk,
		"cover download": coverOnFullDisk,
		"move to local":  moveToFullDisk,
	}
	for name, write := range cases {
		t.Run(name, func(t *testing.T) {
			m := newMoveTest(t, storage.BackendS3, storage.BackendLocal)
			write(t, m, limit.NewDisk(t.TempDir(), math.MaxInt64/2))
			nothingStored(t, m)
		})
	}
}

// nothingStored checks that the local backend has no file.
func nothingStored(t *testing.T, m *moveTest) {
	t.Helper()
	local, err := m.registry.Get(storage.BackendLocal)
	if err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"books/", "covers/"} {
		err := local.List(t.Context(), prefix, func(key string, _ storage.ObjectInfo) error {
			t.Errorf("%s was written", key)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
