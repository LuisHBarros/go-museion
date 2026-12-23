package library

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go-museion/internal/modules/library/api"
)

func TestImportBookBackend(t *testing.T) {
	a := newTestAPI(t)
	d := draft("aa")
	d.StorageBackend = api.BackendS3
	if b := a.imports(t, d); b.StorageBackend != api.BackendS3 || b.CoverBackend != api.BackendLocal {
		t.Errorf("backends = %q, %q; want s3, local", b.StorageBackend, b.CoverBackend)
	}
	// A book a client creates is on the local disk.
	var created bookResponse
	a.do(t, "POST", "books", `{"title":"T","format":"epub","storage_key":"k"}`, http.StatusCreated, &created)
	if created.StorageBackend != api.BackendLocal {
		t.Errorf("created on %q, want local", created.StorageBackend)
	}
}

// A client sees where the file is, but cannot move it.
func TestUpdateKeepsBackends(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	if err := a.svc.SetStorageBackend(t.Context(), b.ID, api.BackendS3); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.SetCover(t.Context(), b.ID, "c.jpg", api.BackendS3); err != nil {
		t.Fatal(err)
	}
	var got bookResponse
	a.do(t, "PUT", fmt.Sprintf("books/%d", b.ID), `{"title":"New"}`, http.StatusOK, &got)
	if got.StorageBackend != api.BackendS3 {
		t.Errorf("storage_backend = %q, want s3", got.StorageBackend)
	}
	files, err := a.svc.BookFiles(t.Context(), b.ID)
	if err != nil || files.StorageBackend != api.BackendS3 || files.CoverBackend != api.BackendS3 {
		t.Errorf("files = %+v, %v; want both on s3", files, err)
	}
}

func TestBookUID(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	if got := a.uid(t, b.ID); got != b.UID {
		t.Errorf("uid = %q, want %q", got, b.UID)
	}
	// SQLite gives the same id to the next book, which must have another uid.
	a.do(t, "DELETE", fmt.Sprintf("books/%d", b.ID), "", http.StatusNoContent, nil)
	if uid, err := a.svc.BookUID(t.Context(), b.ID); uid != "" || err != nil {
		t.Errorf("uid of a deleted book = %q, %v; want none", uid, err)
	}
	if next := a.imports(t, draft("aa")); next.ID != b.ID || next.UID == b.UID {
		t.Errorf("next book = %d %q, want id %d and a uid other than %q", next.ID, next.UID, b.ID, b.UID)
	}
}

func TestBookFiles(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	if err := a.svc.SetCover(t.Context(), b.ID, "covers/1/600.jpg", api.BackendS3); err != nil {
		t.Fatal(err)
	}
	got, err := a.svc.BookFiles(t.Context(), b.ID)
	want := api.StoredFiles{
		BookID: b.ID, StorageKey: b.StorageKey, StorageBackend: api.BackendLocal,
		CoverKey: "covers/1/600.jpg", CoverBackend: api.BackendS3,
	}
	if err != nil || got != want {
		t.Errorf("files = %+v, %v; want %+v", got, err, want)
	}
	if _, err := a.svc.BookFiles(t.Context(), 99); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("files of an unknown book: %v, want ErrNotFound", err)
	}
}

func TestSetBackends(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	checkSetBackend(t, "storage_backend", b.ID, func(id int64, backend string) error {
		return a.svc.SetStorageBackend(t.Context(), id, backend)
	})
	checkSetBackend(t, "cover_backend", b.ID, func(id int64, backend string) error {
		return a.svc.SetCoverBackend(t.Context(), id, backend)
	})
	got, err := a.svc.Books.Get(t.Context(), b.ID)
	if err != nil || got.StorageBackend != api.BackendS3 || got.CoverBackend != api.BackendS3 || !got.UpdatedAt.Equal(b.UpdatedAt) {
		t.Errorf("book = %+v, %v; want both on s3 and updated_at kept", got, err)
	}
}

// checkSetBackend moves the book with this id to s3 with set, and checks the
// errors set returns for an unknown book and an empty backend.
func checkSetBackend(t *testing.T, field string, id int64, set func(id int64, backend string) error) {
	t.Helper()
	for range 2 { // the same backend again is not an error
		if err := set(id, api.BackendS3); err != nil {
			t.Fatalf("%s: %v", field, err)
		}
	}
	if err := set(99, api.BackendS3); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("%s of an unknown book: %v, want ErrNotFound", field, err)
	}
	err := set(id, "")
	if inputErr, ok := errors.AsType[*api.InputError](err); !ok || inputErr.Error() != field+" must be local or s3" {
		t.Errorf("empty %s: %v, want an input error", field, err)
	}
}

// importOn imports a book whose file is on storage and, unless cover is empty,
// whose cover is on cover.
func (a *testAPI) importOn(t *testing.T, sum, storage, cover string) {
	t.Helper()
	d := draft(sum)
	d.StorageBackend = storage
	id := a.imports(t, d).ID
	if cover == "" {
		return
	}
	if err := a.svc.SetCover(t.Context(), id, fmt.Sprintf("covers/%d/600.jpg", id), cover); err != nil {
		t.Fatal(err)
	}
}

// bookIDs returns the book ids of files.
func bookIDs(files []api.StoredFiles) []int64 {
	var ids []int64
	for _, f := range files {
		ids = append(ids, f.BookID)
	}
	return ids
}

func TestFilesToMove(t *testing.T) {
	a := newTestAPI(t)
	a.importOn(t, "a1", api.BackendLocal, "")
	a.importOn(t, "a2", api.BackendS3, api.BackendLocal)
	a.importOn(t, "a3", api.BackendS3, api.BackendS3)
	a.importOn(t, "a4", api.BackendS3, "") // no cover, so its cover_backend local does not count
	tests := []struct {
		target  string
		afterID int64
		limit   int
		want    []int64
	}{
		{api.BackendS3, 0, 10, []int64{1, 2}},
		{api.BackendS3, 1, 10, []int64{2}},
		{api.BackendS3, 0, 1, []int64{1}},
		{api.BackendS3, 2, 10, nil},
		{api.BackendLocal, 0, 10, []int64{2, 3, 4}},
		{api.BackendLocal, 0, 0, nil},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s after %d limit %d", tt.target, tt.afterID, tt.limit), func(t *testing.T) {
			files, err := a.svc.FilesToMove(t.Context(), tt.target, tt.afterID, tt.limit)
			if err != nil || !slices.Equal(bookIDs(files), tt.want) {
				t.Errorf("files = %v, %v; want %v", bookIDs(files), err, tt.want)
			}
		})
	}
	files, err := a.svc.FilesToMove(t.Context(), api.BackendS3, 1, 1)
	want := api.StoredFiles{
		BookID: 2, StorageKey: draft("a2").StorageKey, StorageBackend: api.BackendS3,
		CoverKey: "covers/2/600.jpg", CoverBackend: api.BackendLocal,
	}
	if err != nil || len(files) != 1 || files[0] != want {
		t.Errorf("files = %+v, %v; want %+v", files, err, want)
	}
	for target, want := range map[string]int64{api.BackendS3: 2, api.BackendLocal: 3} {
		if n, err := a.svc.CountFilesToMove(t.Context(), target); err != nil || n != want {
			t.Errorf("count to %s = %d, %v; want %d", target, n, err, want)
		}
	}
}

func TestFilesToMoveUnknownTarget(t *testing.T) {
	a := newTestAPI(t)
	_, listErr := a.svc.FilesToMove(t.Context(), "S3", 0, 10)
	_, countErr := a.svc.CountFilesToMove(t.Context(), "")
	for _, err := range []error{listErr, countErr} {
		if inputErr, ok := errors.AsType[*api.InputError](err); !ok || inputErr.Error() != "target must be local or s3" {
			t.Errorf("error = %v, want an input error", err)
		}
	}
}

func TestFilesDatabaseErrors(t *testing.T) {
	a := newTestAPI(t)
	if err := a.conn.Close(); err != nil {
		t.Fatal(err)
	}
	_, uidErr := a.svc.BookUID(t.Context(), 1)
	_, filesErr := a.svc.BookFiles(t.Context(), 1)
	_, listErr := a.svc.FilesToMove(t.Context(), api.BackendS3, 0, 10)
	_, countErr := a.svc.CountFilesToMove(t.Context(), api.BackendS3)
	storageErr := a.svc.SetStorageBackend(t.Context(), 1, api.BackendS3)
	coverErr := a.svc.SetCoverBackend(t.Context(), 1, api.BackendS3)
	for _, err := range []error{uidErr, filesErr, listErr, countErr, storageErr, coverErr} {
		if err == nil || errors.Is(err, api.ErrNotFound) {
			t.Errorf("error = %v, want the cause", err)
		}
	}
}

// The database itself refuses an unknown backend, and has one settings row.
func TestStorageMigrationConstraints(t *testing.T) {
	a := newTestAPI(t)
	b := a.imports(t, draft("aa"))
	for _, q := range []string{
		"UPDATE books SET storage_backend = 'ftp'",
		"UPDATE books SET cover_backend = 'S3'",
		"UPDATE storage_settings SET active_backend = 'ftp'",
		"INSERT INTO storage_settings (id, updated_at) VALUES (2, CURRENT_TIMESTAMP)",
	} {
		if _, err := a.conn.ExecContext(t.Context(), q); err == nil || !strings.Contains(err.Error(), "constraint") {
			t.Errorf("%s: %v, want a constraint error", q, err)
		}
	}
	var (
		backend, bucket, region, endpoint, prefix string
		pathStyle                                 bool
		n                                         int
		updated                                   time.Time
	)
	err := a.conn.QueryRowContext(t.Context(), `SELECT active_backend, s3_bucket, s3_region, s3_endpoint, s3_prefix,
		s3_path_style, updated_at, (SELECT COUNT(*) FROM storage_settings) FROM storage_settings WHERE id = 1`).
		Scan(&backend, &bucket, &region, &endpoint, &prefix, &pathStyle, &updated, &n)
	if err != nil || backend != "local" || bucket+region+endpoint+prefix != "" || pathStyle || n != 1 ||
		time.Since(updated) > time.Hour || time.Since(updated) < -time.Hour {
		t.Errorf("settings = %q %q %q %q %q %v, %d rows, %v; want the defaults in one row",
			backend, bucket, region, endpoint, prefix, pathStyle, n, err)
	}

	migrate(t, a.conn, "0004_storage.down.sql")
	var columns int
	if err := a.conn.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM pragma_table_info('books')
		WHERE name IN ('storage_backend', 'cover_backend')`).Scan(&columns); err != nil || columns != 0 {
		t.Errorf("%d columns left, %v", columns, err)
	}
	migrate(t, a.conn, "0004_storage.up.sql")
	got, err := a.svc.Books.Get(t.Context(), b.ID)
	if err != nil || got.Title != b.Title || got.StorageBackend != api.BackendLocal || got.CoverBackend != api.BackendLocal {
		t.Errorf("book = %+v, %v; want it kept, on the local disk", got, err)
	}
}
