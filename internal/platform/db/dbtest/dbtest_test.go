package dbtest

import (
	"testing"
	"time"

	"go-museion/internal/platform/db"
)

func TestOpenGivesEachTestItsOwnDatabase(t *testing.T) {
	const count = "SELECT COUNT(*) FROM genres"
	for range 2 {
		conn, d := Open(t)
		var n int
		if err := conn.QueryRowContext(t.Context(), count).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%d genres, %v; want a migrated, empty database", n, err)
		}
		if _, err := d.Exec(t.Context(), conn, `INSERT INTO genres (name, slug, description, created_at, updated_at)
			VALUES ('a', 'a', '', ?, ?)`, db.Now(), db.Now()); err != nil {
			t.Fatal(err)
		}
	}
}

// Every database gives back the time that was saved, in UTC wherever the server runs.
func TestTimesRoundTrip(t *testing.T) {
	zone := time.Local
	t.Cleanup(func() { time.Local = zone })
	time.Local = time.FixedZone("elsewhere", -3*60*60)

	conn, d := Open(t)
	want := db.Now()
	if _, err := d.Exec(t.Context(), conn, "UPDATE storage_settings SET updated_at = ?", want); err != nil {
		t.Fatal(err)
	}
	var got time.Time
	if err := conn.QueryRowContext(t.Context(), "SELECT updated_at FROM storage_settings").Scan(&got); err != nil {
		t.Fatal(err)
	}
	if !got.Equal(want) || got.Location() != time.UTC {
		t.Errorf("read %v, want %v", got, want)
	}
}

func TestMigrateDownAndUp(t *testing.T) {
	conn, d := Open(t)
	Migrate(t, conn, d, "0011_book_uid.down.sql")
	if _, err := conn.ExecContext(t.Context(), "SELECT uid FROM books"); err == nil {
		t.Error("books still has a uid")
	}
	Migrate(t, conn, d, "0011_book_uid.up.sql")
}
