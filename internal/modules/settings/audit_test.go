package settings

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"go-museion/internal/platform/db/dbtest"
	"go-museion/internal/platform/storage"
)

// checkAudit wants these entries in the audit log, as "action:detail", the oldest first.
func checkAudit(t *testing.T, conn *sql.DB, want ...string) {
	t.Helper()
	rows, err := conn.QueryContext(t.Context(),
		`SELECT action, detail, actor_id, actor_name, client_ip, target_id, target_name FROM audit_log ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var action, detail, name, ip, targetName string
		var id int64
		var target sql.NullInt64
		if err := rows.Scan(&action, &detail, &id, &name, &ip, &target, &targetName); err != nil {
			t.Fatal(err)
		}
		got = append(got, action+":"+detail)
		if id != 1 || name != "root" || ip != "192.0.2.1" || target.Valid || targetName != "" {
			t.Errorf("%s by %d %s from %s about %v %q", action, id, name, ip, target, targetName)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("audit log = %q, want %q", got, want)
	}
}

func TestStorageAudit(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, false)
	e.configureS3(t, false) // changes nothing
	addBook(t, e, 1, e.local)
	addBook(t, e, 2, e.local)
	log := []string{"set_storage:s3.bucket, s3.region"}
	checkAudit(t, e.conn, log...)

	// What fails leaves no entry.
	e.setCredentials(false)
	in := StorageSettings{ActiveBackend: storage.BackendS3, S3: S3Settings{Bucket: "other"}}
	if _, err := e.svc.Update(sudoContext(t), in); !errors.Is(err, ErrNoCredentials) {
		t.Fatalf("update without credentials: %v", err)
	}
	if _, err := e.svc.StartMove(sudoContext(t), storage.BackendS3); !errors.Is(err, ErrTargetNotActive) {
		t.Fatalf("move to the other backend: %v", err)
	}
	if _, err := e.svc.CancelMove(sudoContext(t)); !errors.Is(err, ErrNoMove) {
		t.Fatalf("cancel without a move: %v", err)
	}
	e.setCredentials(true)
	checkAudit(t, e.conn, log...)

	e.configureS3(t, true)
	startGated(t, e)
	if _, err := e.svc.StartMove(sudoContext(t), storage.BackendS3); !errors.Is(err, ErrMoveRunning) {
		t.Fatalf("second move: %v", err)
	}
	if _, err := e.svc.CancelMove(sudoContext(t)); err != nil {
		t.Fatal(err)
	}
	checkAudit(t, e.conn, append(log, "set_storage:active_backend", "start_move:s3", "cancel_move:")...)
}

// Without an entry there is no change: here because nobody is logged in.
func TestNoChangeWithoutAudit(t *testing.T) {
	e := newTestEnv(t)
	e.configureS3(t, true)
	addBook(t, e, 1, e.local)
	addBook(t, e, 2, e.local)
	if _, err := e.svc.Update(t.Context(), StorageSettings{ActiveBackend: storage.BackendLocal, S3: S3Settings{Bucket: "books", Region: "eu-west-1"}}); err == nil {
		t.Error("the settings changed")
	}
	if st, err := e.svc.Load(t.Context()); err != nil || st.ActiveBackend != storage.BackendS3 {
		t.Errorf("settings = %+v, %v", st, err)
	}
	if _, err := e.svc.StartMove(t.Context(), storage.BackendS3); err == nil || e.svc.MoveStatus().State != MoveIdle {
		t.Errorf("start: %v, %+v", err, e.svc.MoveStatus())
	}
	startGated(t, e)
	if _, err := e.svc.CancelMove(t.Context()); err == nil || e.svc.MoveStatus().State != MoveRunning {
		t.Errorf("cancel: %v, %+v", err, e.svc.MoveStatus())
	}
}

// Only a cleanup that sudo starts and that can delete files is a change. TestScheduledCleanup
// has the one that nobody starts, without a database to record it in.
func TestCleanupAudit(t *testing.T) {
	c := newCleanupTest(t)
	c.put(c.local, "books/orphan")
	addBook(t, c.testEnv, 1, c.local) // or it refuses to delete all there is
	log := []string{"set_storage:s3.bucket, s3.region"}
	c.run(CleanupOptions{DryRun: true})
	if _, err := c.svc.StartCleanup(t.Context(), CleanupOptions{}); err == nil || c.svc.cleaner.Running() {
		t.Errorf("it started without an entry: %v", err)
	}
	c.check(c.local, true, "books/orphan")
	checkAudit(t, c.conn, log...)
	c.run(CleanupOptions{})
	c.check(c.local, false, "books/orphan")
	c.run(CleanupOptions{Force: true})
	checkAudit(t, c.conn, append(log, "start_cleanup:", "start_cleanup:force")...)
}

func TestServerOptionsAudit(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	opts, err := NewServerOptions(t.Context(), conn, dialect, EnvDefaults{UploadMaxMB: 500})
	if err != nil {
		t.Fatal(err)
	}
	update := func(ctx context.Context, change func(*SavedServerOptions)) error {
		in, err := opts.Saved(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		change(&in)
		_, err = opts.Update(ctx, in)
		return err
	}
	open := func(o *SavedServerOptions) { o.RegistrationMode, o.UploadMaxMB = RegistrationOpen, new(int64(7)) }
	for range 2 { // the second changes nothing
		if err := update(sudoContext(t), open); err != nil {
			t.Fatal(err)
		}
	}
	if err := update(sudoContext(t), func(o *SavedServerOptions) { o.ServerName = "" }); err == nil {
		t.Error("no name was accepted")
	}
	if err := update(t.Context(), func(o *SavedServerOptions) { o.ServerName = "Nobody's" }); err == nil || opts.Current().ServerName == "Nobody's" {
		t.Errorf("a change without an entry: %v", err)
	}
	checkAudit(t, conn, "set_server_options:registration_mode, upload_max_mb")
}

// A new setting has to be in changedStorage or changedOptions, or nobody learns that it
// changed.
func TestEverySettingIsAudited(t *testing.T) {
	check := func(name string, changed []string) {
		t.Helper()
		if len(changed) != 1 {
			t.Errorf("a change of %s is recorded as %q, want one name", name, changed)
		}
	}
	for f := range reflect.TypeFor[SavedServerOptions]().Fields() {
		if f.Name != "UpdatedAt" {
			var in SavedServerOptions
			setSomething(t, reflect.ValueOf(&in).Elem().FieldByIndex(f.Index))
			check(f.Name, changedOptions(new(SavedServerOptions), &in))
		}
	}
	for f := range reflect.TypeFor[S3Settings]().Fields() {
		var in StorageSettings
		setSomething(t, reflect.ValueOf(&in.S3).Elem().FieldByIndex(f.Index))
		check(f.Name, changedStorage(StorageSettings{}, in, ""))
	}
	check("ActiveBackend", changedStorage(StorageSettings{}, StorageSettings{ActiveBackend: "s3"}, ""))
	check("the backend in use", changedStorage(StorageSettings{ActiveBackend: "s3"}, StorageSettings{ActiveBackend: "s3"}, "local"))
}

func setSomething(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Interface().(type) {
	case string:
		v.SetString("x")
	case bool:
		v.SetBool(true)
	case int:
		v.SetInt(1)
	case *int64:
		v.Set(reflect.ValueOf(new(int64)))
	default:
		t.Fatalf("set a %s here", v.Type())
	}
}
