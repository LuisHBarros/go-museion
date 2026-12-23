package settings

import (
	"testing"
	"time"

	"go-museion/internal/platform/db/dbtest"
	"go-museion/internal/platform/storage"
)

func TestRepositoryLoadDefaults(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	got, err := NewRepository(conn, dialect).Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.ActiveBackend != storage.BackendLocal || got.S3 != (S3Settings{}) || got.UpdatedAt.IsZero() {
		t.Errorf("defaults = %+v, want local, no S3 and a time", got)
	}
}

func TestRepositorySaveAndLoad(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	repo := NewRepository(conn, dialect)
	want := StorageSettings{
		ActiveBackend: storage.BackendS3,
		S3: S3Settings{
			Bucket: "books", Region: "eu-west-1", Endpoint: "https://minio.example.com:9000",
			Prefix: "museion/bibliothèque", PathStyle: true,
		},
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
	got.UpdatedAt, want.UpdatedAt = time.Time{}, time.Time{}
	if got != want {
		t.Errorf("loaded %+v, want %+v", got, want)
	}

	// And back to nothing.
	if err := repo.Save(t.Context(), StorageSettings{ActiveBackend: storage.BackendLocal, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.Load(t.Context()); err != nil || got.S3 != (S3Settings{}) || got.S3.PathStyle {
		t.Errorf("after clearing: %+v, %v", got, err)
	}
}

func TestRepositoryErrors(t *testing.T) {
	conn, dialect := dbtest.Open(t)
	repo := NewRepository(conn, dialect)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Load(t.Context()); err == nil {
		t.Error("Load on a closed database: no error")
	}
	if err := repo.Save(t.Context(), StorageSettings{ActiveBackend: storage.BackendLocal}); err == nil {
		t.Error("Save on a closed database: no error")
	}
}
