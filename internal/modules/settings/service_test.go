package settings

import (
	"errors"
	"strings"
	"testing"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/storage"
)

func TestUpdateValidates(t *testing.T) {
	e := newTestEnv(t)
	s3 := func(s S3Settings) StorageSettings { return StorageSettings{ActiveBackend: storage.BackendLocal, S3: s} }
	tests := []struct {
		name  string
		in    StorageSettings
		field string
	}{
		{"unknown backend", StorageSettings{ActiveBackend: "S3"}, "active_backend"},
		{"empty backend", StorageSettings{}, "active_backend"},
		{"s3 without bucket", StorageSettings{ActiveBackend: storage.BackendS3}, "s3.bucket"},
		{"region without bucket", s3(S3Settings{Region: "eu-west-1"}), "s3.bucket"},
		{"path style without bucket", s3(S3Settings{PathStyle: true}), "s3.bucket"},
		{"long bucket", s3(S3Settings{Bucket: strings.Repeat("b", MaxBucketLength+1)}), "s3.bucket"},
		{"bucket with slash", s3(S3Settings{Bucket: "a/b"}), "s3.bucket"},
		{"bucket with space", s3(S3Settings{Bucket: "a b"}), "s3.bucket"},
		{"long region", s3(S3Settings{Bucket: "b", Region: strings.Repeat("r", MaxRegionLength+1)}), "s3.region"},
		{"region with tab", s3(S3Settings{Bucket: "b", Region: "eu\twest"}), "s3.region"},
		{"long endpoint", s3(S3Settings{Bucket: "b", Endpoint: "https://" + strings.Repeat("e", MaxEndpointLength)}), "s3.endpoint"},
		{"ftp endpoint", s3(S3Settings{Bucket: "b", Endpoint: "ftp://minio"}), "s3.endpoint"},
		{"endpoint without host", s3(S3Settings{Bucket: "b", Endpoint: "https://"}), "s3.endpoint"},
		{"endpoint with credentials", s3(S3Settings{Bucket: "b", Endpoint: "https://key:secret@minio"}), "s3.endpoint"},
		{"long prefix", s3(S3Settings{Bucket: "b", Prefix: strings.Repeat("p", MaxPrefixLength+1)}), "s3.prefix"},
		{"prefix going up", s3(S3Settings{Bucket: "b", Prefix: "../books"}), "s3.prefix"},
		{"absolute prefix", s3(S3Settings{Bucket: "b", Prefix: "/books"}), "s3.prefix"},
		{"prefix with backslash", s3(S3Settings{Bucket: "b", Prefix: `a\b`}), "s3.prefix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := e.svc.Update(sudoContext(t), tt.in)
			inputErr, ok := errors.AsType[*InputError](err)
			if !ok || inputErr.Field != tt.field {
				t.Errorf("Update = %v, want an *InputError on %s", err, tt.field)
			}
		})
	}
	if len(e.opened) != 0 {
		t.Errorf("S3 clients made for invalid settings: %v", e.opened)
	}
}

func TestUpdateNormalizes(t *testing.T) {
	e := newTestEnv(t)
	got, err := e.svc.Update(sudoContext(t), StorageSettings{
		ActiveBackend: " local ",
		S3:            S3Settings{Bucket: " books ", Prefix: "museion/books/", Endpoint: " http://minio:9000 "},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := S3Settings{Bucket: "books", Prefix: "museion/books", Endpoint: "http://minio:9000"}
	if got.ActiveBackend != storage.BackendLocal || got.S3 != want {
		t.Errorf("saved %+v, want local and %+v", got, want)
	}
}

func TestUpdateConfiguresS3(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, false)
	if s, err := e.registry.Get(storage.BackendS3); err != nil || s != e.s3 {
		t.Errorf("s3 backend = %v, %v; want the new client", s, err)
	}
	if active, _ := e.registry.Active(); active != storage.BackendLocal {
		t.Errorf("active = %s, want local", active)
	}
	if len(e.opened) != 1 || e.opened[0].Bucket != "books" || e.opened[0].Region != "eu-west-1" {
		t.Errorf("clients made with %+v", e.opened)
	}
	// Saving the same settings again needs no new client.
	e.configureS3(t, false)
	if len(e.opened) != 1 {
		t.Errorf("%d clients made, want 1", len(e.opened))
	}

	e.configureS3(t, true)
	if active, _ := e.registry.Active(); active != storage.BackendS3 {
		t.Errorf("active = %s, want s3", active)
	}
	saved, err := e.svc.Load(t.Context())
	if err != nil || saved.ActiveBackend != storage.BackendS3 || saved.S3.Bucket != "books" {
		t.Errorf("saved %+v, %v", saved, err)
	}
}

func TestUpdateChecksS3(t *testing.T) {
	e := newTestEnv(t)
	in := StorageSettings{ActiveBackend: storage.BackendS3, S3: S3Settings{Bucket: "books"}}

	e.setCredentials(false)
	if _, err := e.svc.Update(sudoContext(t), in); !errors.Is(err, ErrNoCredentials) {
		t.Errorf("without credentials: %v, want ErrNoCredentials", err)
	}
	e.setCredentials(true)

	e.s3.checkErr = errors.New("access denied")
	if _, err := e.svc.Update(sudoContext(t), in); !errors.As(err, new(*CheckError)) {
		t.Errorf("bucket not writable: %v, want a *CheckError", err)
	}
	e.s3.checkErr = nil

	e.setNewS3Err(errors.New("needs a region"))
	if _, err := e.svc.Update(sudoContext(t), in); !errors.As(err, new(*CheckError)) {
		t.Errorf("client not made: %v, want a *CheckError", err)
	}
	e.setNewS3Err(nil)

	// Nothing changed.
	if _, err := e.registry.Get(storage.BackendS3); err == nil {
		t.Error("s3 backend configured after failed updates")
	}
	if saved, _ := e.svc.Load(t.Context()); saved.ActiveBackend != storage.BackendLocal || saved.S3.Bucket != "" {
		t.Errorf("saved %+v after failed updates", saved)
	}
}

func TestUpdateKeepsS3LocationWithFiles(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, true)
	e.catalog.add(api.StoredFiles{BookID: 1, StorageKey: "a.epub", StorageBackend: api.BackendS3})

	for name, s := range map[string]S3Settings{
		"bucket":   {Bucket: "other", Region: "eu-west-1"},
		"endpoint": {Bucket: "books", Region: "eu-west-1", Endpoint: "http://minio"},
		"prefix":   {Bucket: "books", Region: "eu-west-1", Prefix: "museion"},
	} {
		_, err := e.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendS3, S3: s})
		if !errors.Is(err, ErrFilesOnS3) {
			t.Errorf("changing the %s: %v, want ErrFilesOnS3", name, err)
		}
	}
	// The same objects in another way.
	same := S3Settings{Bucket: "books", Region: "us-east-1", PathStyle: true}
	if _, err := e.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendS3, S3: same}); err != nil {
		t.Errorf("changing the region and path style: %v", err)
	}
	// Removing S3 is refused while it is active, and then while files are there.
	if _, err := e.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendLocal}); !errors.Is(err, ErrS3Active) {
		t.Errorf("removing active S3: %v, want ErrS3Active", err)
	}
	e.configureS3(t, false)
	if _, err := e.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendLocal}); !errors.Is(err, ErrFilesOnS3) {
		t.Errorf("removing S3 with files: %v, want ErrFilesOnS3", err)
	}

	e.catalog.add(api.StoredFiles{BookID: 1, StorageKey: "a.epub", StorageBackend: api.BackendLocal})
	if _, err := e.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendLocal}); err != nil {
		t.Fatalf("removing S3 without files: %v", err)
	}
	if _, err := e.registry.Get(storage.BackendS3); err == nil {
		t.Error("s3 backend still configured")
	}
}

func TestUpdateRefusedWhileMoving(t *testing.T) {
	e := newTestEnv(t)
	e.svc.mover.mu.Lock()
	e.svc.mover.status.State = MoveRunning
	e.svc.mover.mu.Unlock()
	_, err := e.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendLocal})
	if !errors.Is(err, ErrMoveRunning) {
		t.Errorf("Update during a move: %v, want ErrMoveRunning", err)
	}
	e.svc.mover.mu.Lock()
	e.svc.mover.status.State = MoveDone
	e.svc.mover.mu.Unlock()
}

func TestUpdateKeepsRegistryIfSaveFails(t *testing.T) {
	e := newTestEnv(t)
	if err := e.conn.Close(); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.Update(sudoContext(t), StorageSettings{ActiveBackend: storage.BackendS3, S3: S3Settings{Bucket: "b"}})
	if err == nil {
		t.Fatal("Update on a closed database: no error")
	}
	if active, _ := e.registry.Active(); active != storage.BackendLocal {
		t.Errorf("active = %s, want local", active)
	}
	if _, err := e.registry.Get(storage.BackendS3); err == nil {
		t.Error("s3 backend configured")
	}
	if _, err := e.svc.View(t.Context()); err == nil {
		t.Error("View on a closed database: no error")
	}
}

// saveDirectly writes settings as a previous run of the server would have.
func saveDirectly(t *testing.T, e *testEnv, s StorageSettings) {
	t.Helper()
	s.UpdatedAt = db.Now()
	if err := e.svc.repo.Save(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

func TestApplyWithoutS3(t *testing.T) {
	e := newTestEnv(t)
	if err := e.svc.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.registry.Get(storage.BackendS3); err == nil || len(e.opened) != 0 {
		t.Error("s3 configured without settings")
	}
}

func TestApplyS3Inactive(t *testing.T) {
	e := newTestEnv(t)
	e.s3.checkErr = errors.New("not checked when inactive")
	saveDirectly(t, e, StorageSettings{ActiveBackend: storage.BackendLocal, S3: S3Settings{Bucket: "b"}})
	if err := e.svc.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.registry.Get(storage.BackendS3); err != nil {
		t.Errorf("s3 not configured: %v", err)
	}
	if active, _ := e.registry.Active(); active != storage.BackendLocal {
		t.Errorf("active = %s, want local", active)
	}
}

func TestApplyS3Active(t *testing.T) {
	e := newTestEnv(t)
	saveDirectly(t, e, StorageSettings{ActiveBackend: storage.BackendS3, S3: S3Settings{Bucket: "b"}})
	if err := e.svc.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if active, _ := e.registry.Active(); active != storage.BackendS3 {
		t.Errorf("active = %s, want s3", active)
	}
	if v, _ := e.svc.View(t.Context()); v.Problem != "" || v.InUse != storage.BackendS3 {
		t.Errorf("view = %+v", v)
	}
}

func TestApplyDatabaseClosed(t *testing.T) {
	e := newTestEnv(t)
	_ = e.conn.Close()
	if err := e.svc.Apply(t.Context()); err == nil {
		t.Error("no error")
	}
}

// S3 down at startup leaves the server running on the local disk, and saving the
// settings again puts S3 back.
func TestApplyWithS3Down(t *testing.T) {
	e := newTestEnv(t)
	saved := StorageSettings{ActiveBackend: storage.BackendS3, S3: S3Settings{Bucket: "b"}}
	saveDirectly(t, e, saved)
	e.s3.checkErr = errors.New("connection refused")
	if err := e.svc.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	v, err := e.svc.View(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if v.InUse != storage.BackendLocal || v.Settings.ActiveBackend != storage.BackendS3 ||
		!strings.Contains(v.Problem, "connection refused") || !v.CredentialsAvailable {
		t.Errorf("view = %+v, want local in use and the problem", v)
	}
	// The files already on S3 can still be read.
	if _, err := e.registry.Get(storage.BackendS3); err != nil {
		t.Errorf("s3 not configured: %v", err)
	}

	e.s3.checkErr = nil
	if _, err := e.svc.Update(sudoContext(t), saved); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.svc.View(t.Context()); v.InUse != storage.BackendS3 || v.Problem != "" {
		t.Errorf("after saving again: %+v", v)
	}
}

func TestApplyWithoutS3Client(t *testing.T) {
	e := newTestEnv(t)
	saved := StorageSettings{ActiveBackend: storage.BackendLocal, S3: S3Settings{Bucket: "b"}}
	saveDirectly(t, e, saved)
	e.setNewS3Err(errors.New("no region"))
	if err := e.svc.Apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v, _ := e.svc.View(t.Context()); !strings.Contains(v.Problem, "no region") {
		t.Errorf("problem = %q", v.Problem)
	}
	// Saving the same settings makes the client that is missing.
	e.setNewS3Err(nil)
	if _, err := e.svc.Update(sudoContext(t), saved); err != nil {
		t.Fatal(err)
	}
	if _, err := e.registry.Get(storage.BackendS3); err != nil {
		t.Errorf("s3 not configured: %v", err)
	}
}

func TestStartMoveChecksTarget(t *testing.T) {
	e := newTestEnv(t)
	if _, err := e.svc.StartMove(sudoContext(t), "nas"); !errors.As(err, new(*InputError)) {
		t.Errorf("unknown target: %v, want an *InputError", err)
	}
	if _, err := e.svc.StartMove(sudoContext(t), storage.BackendS3); !errors.Is(err, ErrTargetNotActive) {
		t.Errorf("target not active: %v, want ErrTargetNotActive", err)
	}
	if _, err := e.svc.CancelMove(sudoContext(t)); !errors.Is(err, ErrNoMove) {
		t.Errorf("cancel without a move: %v, want ErrNoMove", err)
	}
}

func TestNewS3(t *testing.T) {
	client, err := newS3(t.Context(), storage.S3Options{Bucket: "books", Endpoint: "http://127.0.0.1:1"})
	if err != nil || client == nil {
		t.Errorf("newS3 = %v, %v, want a client", client, err)
	}
	// A nil *storage.S3 in the interface would not be nil.
	if client, err := newS3(t.Context(), storage.S3Options{}); err == nil || client != nil {
		t.Errorf("newS3 without a bucket = %v, %v, want nil and an error", client, err)
	}
}
