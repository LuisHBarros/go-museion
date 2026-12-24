package db

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

// recorder is a Querier that notes the query it gets and runs nothing.
type recorder struct {
	method string
	query  string
	args   []any
}

func (r *recorder) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	r.method, r.query, r.args = "Exec", query, args
	return nil, nil
}

func (*recorder) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	panic("unexpected multi-row query")
}

func (r *recorder) QueryRowContext(_ context.Context, query string, args ...any) *sql.Row {
	r.method, r.query, r.args = "QueryRow", query, args
	return nil
}

func TestDialectRebindsQueries(t *testing.T) {
	const q = "UPDATE t SET a = ? WHERE id = ?"
	for dialect, want := range map[Dialect]string{
		SQLite:   q,
		MySQL:    q,
		Postgres: "UPDATE t SET a = $1 WHERE id = $2",
	} {
		for name, run := range map[string]func(*recorder){
			"Exec":     func(r *recorder) { _, _ = dialect.Exec(t.Context(), r, q, "x", 7) },
			"QueryRow": func(r *recorder) { dialect.QueryRow(t.Context(), r, q, "x", 7) },
		} {
			r := &recorder{}
			run(r)
			if r.method != name {
				t.Errorf("%s %s called %s", dialect, name, r.method)
			}
			if r.query != want || !slices.Equal(r.args, []any{"x", 7}) {
				t.Errorf("%s %s ran %q with %v, want %q", dialect, name, r.query, r.args, want)
			}
		}
	}
}

func TestDialectUpsert(t *testing.T) {
	const insert = "INSERT INTO t (a, b, c, d) SELECT ?, ?, ?, ? FROM u WHERE id = ?"
	for dialect, want := range map[Dialect]string{
		SQLite:   insert + " ON CONFLICT (a, b) DO UPDATE SET c = excluded.c, d = excluded.d",
		Postgres: insert + " ON CONFLICT (a, b) DO UPDATE SET c = excluded.c, d = excluded.d",
		MySQL:    insert + " ON DUPLICATE KEY UPDATE c = VALUES(c), d = VALUES(d)",
	} {
		if got := dialect.Upsert("t", []string{"a", "b"}, []string{"c", "d"}, "u WHERE id = ?"); got != want {
			t.Errorf("%s: %s\nwant %s", dialect, got, want)
		}
	}
}
