package settings

import (
	"errors"
	"testing"
	"time"

	"go-museion/internal/platform/db/dbtest"
)

func TestServerOptionsUpdate(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	env := EnvDefaults{UploadMaxMB: 500, ScanInterval: 2 * time.Hour}
	opts, err := NewServerOptions(t.Context(), conn, dialect, env)
	if err != nil {
		t.Fatal(err)
	}
	if got := opts.Current(); got.UploadMaxBytes != 500<<20 || got.ScanInterval != 2*time.Hour || got.RegistrationOpen {
		t.Errorf("at start: %+v", got)
	}

	in := validServerOptions()
	in.ServerName, in.RegistrationMode = " Home ", RegistrationOpen
	in.UploadMaxMB, in.ScanIntervalMinutes, in.SessionTTLHours = ptr(100), ptr(30), 24
	saved, err := opts.Update(sudoContext(t), in)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ServerName != "Home" || saved.UpdatedAt.IsZero() {
		t.Errorf("saved = %+v", saved)
	}
	want := saved.effective(env)
	if got := opts.Current(); got != want || got.UploadMaxBytes != 100<<20 || got.ScanInterval != 30*time.Minute ||
		got.SessionTTL != 24*time.Hour || !got.RegistrationOpen || got.ServerName != "Home" {
		t.Errorf("Current after Update = %+v", got)
	}

	// A new service on the same database, as after a restart.
	again, err := NewServerOptions(t.Context(), conn, dialect, env)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Current(); got != want {
		t.Errorf("after a restart = %+v, want %+v", got, want)
	}

	// Back to the environment.
	in.UploadMaxMB, in.ScanIntervalMinutes = nil, nil
	if _, err := opts.Update(sudoContext(t), in); err != nil {
		t.Fatal(err)
	}
	if got := opts.Current(); got.UploadMaxBytes != 500<<20 || got.ScanInterval != 2*time.Hour {
		t.Errorf("after null: %+v", got)
	}
}

func TestServerOptionsUpdateRefused(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	opts, err := NewServerOptions(t.Context(), conn, dialect, EnvDefaults{UploadMaxMB: 500})
	if err != nil {
		t.Fatal(err)
	}
	before := opts.Current()
	in := validServerOptions()
	in.UploadMaxMB = ptr(501)
	_, err = opts.Update(sudoContext(t), in)
	var inputErr *InputError
	if !errors.As(err, &inputErr) || inputErr.Field != "upload_max_mb" {
		t.Fatalf("Update above the ceiling = %v, want an InputError on upload_max_mb", err)
	}
	if got := opts.Current(); got != before {
		t.Errorf("Current changed: %+v", got)
	}
	if opts.UploadCeilingMB() != 500 {
		t.Errorf("ceiling = %d, want 500", opts.UploadCeilingMB())
	}

	// A failed save changes nothing either.
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := opts.Update(sudoContext(t), validServerOptions()); err == nil {
		t.Error("Update on a closed database: no error")
	}
	if got := opts.Current(); got != before {
		t.Errorf("Current changed: %+v", got)
	}
}

func TestNewServerOptionsFails(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := NewServerOptions(t.Context(), conn, dialect, EnvDefaults{}); err == nil {
		t.Error("NewServerOptions on a closed database: no error")
	}
}
