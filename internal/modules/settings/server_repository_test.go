package settings

import (
	"testing"
	"time"

	"go-museion/internal/platform/db/dbtest"
)

func TestServerRepositoryLoadDefaults(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	got, err := NewServerRepository(conn, dialect).Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.UpdatedAt.IsZero() {
		t.Error("no UpdatedAt")
	}
	got.UpdatedAt = time.Time{}
	want := validServerOptions()
	if got.UploadMaxMB != nil || got.ScanIntervalMinutes != nil || got.ServerName != want.ServerName ||
		got.RegistrationMode != want.RegistrationMode || got.SessionTTLHours != want.SessionTTLHours ||
		got.LoginMaxAttempts != want.LoginMaxAttempts || got.LoginLockoutMinutes != want.LoginLockoutMinutes ||
		got.ComicMemoryMB != want.ComicMemoryMB {
		t.Errorf("defaults = %+v, want %+v", got, want)
	}
}

func TestServerRepositorySaveAndLoad(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	repo := NewServerRepository(conn, dialect)
	want := SavedServerOptions{
		ServerName: "Bibliothèque", RegistrationMode: RegistrationOpen,
		UploadMaxMB: ptr(300), ScanIntervalMinutes: ptr(0),
		SessionTTLHours: 24, LoginMaxAttempts: 10, LoginLockoutMinutes: 60, CleanupIntervalHours: 48, ComicMemoryMB: 300,
		UpdatedAt: time.Date(2026, 3, 14, 15, 9, 26, 535897000, time.UTC),
	}
	if err := repo.Save(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !got.UpdatedAt.Equal(want.UpdatedAt) {
		t.Errorf("UpdatedAt = %v, want %v", got.UpdatedAt, want.UpdatedAt)
	}
	if got.UploadMaxMB == nil || *got.UploadMaxMB != 300 || got.ScanIntervalMinutes == nil || *got.ScanIntervalMinutes != 0 {
		t.Errorf("nullable = %v, %v", got.UploadMaxMB, got.ScanIntervalMinutes)
	}
	got.UpdatedAt, want.UpdatedAt = time.Time{}, time.Time{}
	got.UploadMaxMB, want.UploadMaxMB, got.ScanIntervalMinutes, want.ScanIntervalMinutes = nil, nil, nil, nil
	if got != want {
		t.Errorf("loaded %+v, want %+v", got, want)
	}

	// And back to the environment's values.
	want.UpdatedAt = time.Now()
	if err := repo.Save(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.Load(t.Context()); err != nil || got.UploadMaxMB != nil || got.ScanIntervalMinutes != nil {
		t.Errorf("after clearing: %+v, %v", got, err)
	}
}

func TestServerRepositoryChecks(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	repo := NewServerRepository(conn, dialect)
	for _, change := range []func(*SavedServerOptions){
		func(s *SavedServerOptions) { s.RegistrationMode = "invite" },
		func(s *SavedServerOptions) { s.UploadMaxMB = ptr(0) },
		func(s *SavedServerOptions) { s.ScanIntervalMinutes = ptr(5) },
		func(s *SavedServerOptions) { s.SessionTTLHours = 0 },
		func(s *SavedServerOptions) { s.LoginMaxAttempts = 51 },
		func(s *SavedServerOptions) { s.LoginLockoutMinutes = 0 },
		func(s *SavedServerOptions) { s.CleanupIntervalHours = 721 },
		func(s *SavedServerOptions) { s.ComicMemoryMB = 49 },
	} {
		s := validServerOptions()
		s.UpdatedAt = time.Now()
		change(&s)
		if err := repo.Save(t.Context(), s); err == nil {
			t.Errorf("Save(%+v): the database accepted it", s)
		}
	}
}

func TestServerRepositoryErrors(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	repo := NewServerRepository(conn, dialect)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(t.Context()); err == nil {
		t.Error("Load on a closed database: no error")
	}
	if err := repo.Save(t.Context(), validServerOptions()); err == nil {
		t.Error("Save on a closed database: no error")
	}
}
