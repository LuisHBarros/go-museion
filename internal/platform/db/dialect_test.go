package db

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

// recorder is a Querier that notes the query it gets and runs nothing.
type recorder struct {
	query string
	args  []any
}

func (r *recorder) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	r.query, r.args = query, args
	return nil, nil
}

func (r *recorder) QueryContext(_ context.Context, query string, args ...any) (*sql.Rows, error) {
	r.query, r.args = query, args
	return nil, nil
}

func (r *recorder) QueryRowContext(_ context.Context, query string, args ...any) *sql.Row {
	r.query, r.args = query, args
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
			if r.query != want || !slices.Equal(r.args, []any{"x", 7}) {
				t.Errorf("%s %s ran %q with %v, want %q", dialect, name, r.query, r.args, want)
			}
		}
	}
}
