package library

import (
	"database/sql"
	"errors"
	"maps"
	"testing"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
	"go-museion/internal/platform/db/dbtest"
)

// importWithJob imports a book that has a cover to make.
func (a *testAPI) importWithJob(t *testing.T, sum string) *Book {
	t.Helper()
	d := draft(sum)
	d.HasCover = true
	return a.imports(t, d)
}

// nextJob returns the job due now, or fails if there is none.
func (a *testAPI) nextJob(t *testing.T, now time.Time) api.CoverJob {
	t.Helper()
	job, found, err := a.svc.NextCoverJob(t.Context(), now)
	if err != nil || !found {
		t.Fatalf("next job: found %v, %v", found, err)
	}
	return job
}

func (a *testAPI) noJob(t *testing.T, now time.Time) {
	t.Helper()
	if job, found, err := a.svc.NextCoverJob(t.Context(), now); found || err != nil {
		t.Errorf("next job = %+v, %v; want none", job, err)
	}
}

func TestCoverJobLife(t *testing.T) {
	a := newTestAPI(t)
	a.imports(t, draft("no cover"))
	first, second := a.importWithJob(t, "aa"), a.importWithJob(t, "bb")
	a.checkCount(t, 2, "cover_jobs")

	now := db.Now()
	job := a.nextJob(t, now)
	want := api.CoverJob{BookID: first.ID, BookUID: first.UID, Format: "epub", StorageKey: first.StorageKey, StorageBackend: api.BackendLocal}
	if job != want {
		t.Errorf("job = %+v, want %+v", job, want)
	}

	// Tried once: the other one is next, and this one again when its time comes. The
	// fractions of a second must not matter to SQLite, which compares text.
	later := now.Add(time.Minute).Truncate(time.Second)
	job.Attempts = 1
	if err := a.svc.SaveCoverJob(t.Context(), job, 0, &later, "disk full"); err != nil {
		t.Fatal(err)
	}
	if got := a.nextJob(t, now); got.BookID != second.ID {
		t.Errorf("next job is of book %d, want %d", got.BookID, second.ID)
	}
	if err := a.svc.SetCover(t.Context(), second.ID, second.UID, "covers/x/1/600.jpg", api.BackendLocal); err != nil {
		t.Fatal(err)
	}
	a.noJob(t, later.Add(-time.Microsecond))
	if got := a.nextJob(t, later); got != job {
		t.Errorf("job = %+v, want %+v", got, job)
	}
	a.nextJob(t, later.Add(time.Microsecond))

	// Given up, then asked for again.
	job.Attempts = 6
	if err := a.svc.SaveCoverJob(t.Context(), job, 1, nil, "disk full"); err != nil {
		t.Fatal(err)
	}
	a.noJob(t, now.AddDate(10, 0, 0))
	if n, err := a.svc.RetryCoverJobs(t.Context()); n != 1 || err != nil {
		t.Errorf("RetryCoverJobs = %d, %v; want 1", n, err)
	}
	if got := a.nextJob(t, db.Now()); got.BookID != first.ID || got.Attempts != 0 {
		t.Errorf("job = %+v, want the one of book %d from the start", got, first.ID)
	}

	if err := a.svc.DeleteCoverJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	a.checkCount(t, 0, "cover_jobs")
}

// The job of a book ends with it, and nobody can touch the one of the next book.
func TestCoverJobOfAnotherBook(t *testing.T) {
	a := newTestAPI(t)
	b := a.importWithJob(t, "aa")
	old := a.nextJob(t, db.Now())
	old.BookUID = "of the book that had the id before"
	if err := errors.Join(a.svc.SaveCoverJob(t.Context(), old, 0, nil, "x"), a.svc.DeleteCoverJob(t.Context(), old)); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.SetCover(t.Context(), b.ID, old.BookUID, "covers/x/1/600.jpg", api.BackendLocal); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("SetCover = %v, want ErrNotFound", err)
	}
	if got := a.nextJob(t, db.Now()); got.BookUID != b.UID {
		t.Errorf("job = %+v, want it as it was", got)
	}
	if err := a.svc.Books.Delete(t.Context(), b.ID); err != nil {
		t.Fatal(err)
	}
	a.checkCount(t, 0, "cover_jobs")
}

// An import that fails leaves no job, as there is no book.
func TestCoverJobIsPartOfTheImport(t *testing.T) {
	a := newTestAPI(t)
	a.importWithJob(t, "aa")
	d := draft("aa")
	d.HasCover = true
	if _, _, err := a.svc.ImportBook(t.Context(), d); !errors.Is(err, api.ErrExists) {
		t.Fatalf("import = %v, want ErrExists", err)
	}
	a.checkCount(t, 1, "cover_jobs")
}

// The migration makes up for the covers lost before there were jobs.
func TestCoverJobsMigration(t *testing.T) {
	a := newTestAPI(t)
	lost, made := a.imports(t, draft("aa")), a.imports(t, draft("bb"))
	if err := a.svc.SetCover(t.Context(), made.ID, made.UID, "covers/x/1/600.jpg", api.BackendLocal); err != nil {
		t.Fatal(err)
	}
	a.do(t, "POST", "books", `{"title":"Manual","format":"pdf","storage_key":"manual.pdf"}`, 201, nil)
	dbtest.Migrate(t, a.conn, a.dialect, "0012_cover_jobs.down.sql", "0012_cover_jobs.up.sql")
	a.checkCount(t, 1, "cover_jobs")
	if job := a.nextJob(t, time.Now().Add(time.Second)); job.BookID != lost.ID {
		t.Errorf("job of book %d, want %d", job.BookID, lost.ID)
	}
	var created sql.NullTime
	if err := a.conn.QueryRowContext(t.Context(), "SELECT created_at FROM cover_jobs").Scan(&created); err != nil || !created.Valid {
		t.Errorf("created_at = %v, %v", created, err)
	}
}

func TestCoverJobStates(t *testing.T) {
	a := newTestAPI(t)
	now := db.Now()
	check := func(due, waiting, gaveUp int64, oldest time.Duration) {
		t.Helper()
		want := map[string]int64{"due": due, "waiting": waiting, "gave_up": gaveUp}
		if got, age, err := a.svc.CoverJobStates(t.Context(), now); err != nil || !maps.Equal(got, want) || age != oldest {
			t.Errorf("states = %v, %v, %v; want %v, %v", got, age, err, want, oldest)
		}
	}
	check(0, 0, 0, 0)

	save := func(sum string, next *time.Time) {
		t.Helper()
		b := a.importWithJob(t, sum)
		job := api.CoverJob{BookID: b.ID, BookUID: b.UID, Attempts: 1}
		if err := a.svc.SaveCoverJob(t.Context(), job, 0, next, "disk full"); err != nil {
			t.Fatal(err)
		}
	}
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	save("gave up", nil)
	save("later", at(time.Microsecond))
	check(0, 1, 1, 0)
	save("now", at(0)) // due, as for the worker
	check(1, 1, 1, 0)
	// Another time zone, and no fraction of a second: SQLite compares text.
	whole := now.Add(-time.Hour).Truncate(time.Second).In(time.FixedZone("", 5*3600))
	save("an hour ago", &whole)
	save("half an hour ago", at(-30*time.Minute))
	check(3, 1, 1, now.Sub(whole))
	now = now.In(time.FixedZone("", -5*3600))
	check(3, 1, 1, now.Sub(whole))
}

// The jobs of the migration have the time of the database, in its own format.
func TestCoverJobStatesAfterTheMigration(t *testing.T) {
	a := newTestAPI(t)
	a.imports(t, draft("aa"))
	dbtest.Migrate(t, a.conn, a.dialect, "0012_cover_jobs.down.sql", "0012_cover_jobs.up.sql")
	states, age, err := a.svc.CoverJobStates(t.Context(), time.Now().Add(time.Hour))
	if err != nil || states["due"] != 1 || age < 59*time.Minute || age > 61*time.Minute {
		t.Errorf("states = %v, %v, %v; want one that is due for an hour", states, age, err)
	}
}

func TestCoverJobDatabaseErrors(t *testing.T) {
	a := newTestAPI(t)
	if err := a.conn.Close(); err != nil {
		t.Fatal(err)
	}
	_, _, nextErr := a.svc.NextCoverJob(t.Context(), time.Now())
	_, retryErr := a.svc.RetryCoverJobs(t.Context())
	_, sizeErr := a.svc.TotalSize(t.Context())
	_, keysErr := a.svc.KeysInUse(t.Context(), api.BackendLocal, []string{"a"})
	_, _, statesErr := a.svc.CoverJobStates(t.Context(), time.Now())
	for i, err := range []error{
		nextErr, retryErr, sizeErr, keysErr, statesErr,
		a.svc.SaveCoverJob(t.Context(), api.CoverJob{}, 0, nil, ""), a.svc.DeleteCoverJob(t.Context(), api.CoverJob{}),
		a.svc.Books.Delete(t.Context(), 1),
	} {
		if err == nil || errors.Is(err, api.ErrNotFound) {
			t.Errorf("error %d = %v, want the cause", i, err)
		}
	}
}

// A retry asked for while the last attempt runs must survive the failure of that attempt.
func TestCoverRetryDuringTheLastAttempt(t *testing.T) {
	a := newTestAPI(t)
	a.importWithJob(t, "aa")
	job := a.nextJob(t, db.Now())
	job.Attempts = 6
	if err := a.svc.SaveCoverJob(t.Context(), job, 0, nil, "interrupted"); err != nil {
		t.Fatal(err)
	}
	if n, err := a.svc.RetryCoverJobs(t.Context()); n != 1 || err != nil {
		t.Fatalf("RetryCoverJobs = %d, %v; want 1", n, err)
	}
	if err := a.svc.SaveCoverJob(t.Context(), job, 6, nil, "disk full"); err != nil {
		t.Fatal(err)
	}
	a.nextJob(t, db.Now())
}
