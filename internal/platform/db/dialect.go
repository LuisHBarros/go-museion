package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// Dialect is the kind of database in use. It adapts queries written with ?
// placeholders to what that database expects.
type Dialect string

// The supported databases. Open picks one from Options.Driver.
const (
	SQLite   Dialect = "sqlite"
	Postgres Dialect = "postgres"
	MySQL    Dialect = "mysql"
)

// Rebind turns ? placeholders into $1, $2... for Postgres.
func (d Dialect) Rebind(q string) string {
	if d != Postgres {
		return q
	}
	var b strings.Builder
	n := 0
	for _, c := range q {
		if c == '?' {
			n++
			_, err := fmt.Fprintf(&b, "$%d", n)
			if err != nil {
				return ""
			}
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// Query runs a query that returns rows. The caller must close them.
func (d Dialect) Query(ctx context.Context, conn Querier, q string, args ...any) (*sql.Rows, error) {
	return conn.QueryContext(ctx, d.Rebind(q), args...)
}

// QueryRow runs a query with ? placeholders that returns at most one row.
func (d Dialect) QueryRow(ctx context.Context, conn Querier, q string, args ...any) *sql.Row {
	return conn.QueryRowContext(ctx, d.Rebind(q), args...)
}

// Exec runs a statement with ? placeholders that returns no rows.
func (d Dialect) Exec(ctx context.Context, conn Querier, q string, args ...any) (sql.Result, error) {
	return conn.ExecContext(ctx, d.Rebind(q), args...)
}

// Upsert returns an INSERT that updates setCols instead when a row with the same
// keyCols exists. Its ? placeholders are the values of keyCols and then of setCols.
// keyCols must be the primary key or a unique constraint of the table. The names
// become part of the SQL text, so they must be constants, never input.
func (d Dialect) Upsert(table string, keyCols, setCols []string) string {
	cols := slices.Concat(keyCols, setCols)
	conflict, value := " ON CONFLICT ("+strings.Join(keyCols, ", ")+") DO UPDATE SET ", "excluded.%s"
	if d == MySQL {
		conflict, value = " ON DUPLICATE KEY UPDATE ", "VALUES(%s)"
	}
	sets := make([]string, len(setCols))
	for i, c := range setCols {
		sets[i] = c + " = " + fmt.Sprintf(value, c)
	}
	return "INSERT INTO " + table + " (" + strings.Join(cols, ", ") + ") VALUES (" +
		strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ") + ")" + conflict + strings.Join(sets, ", ")
}

// InsertID runs an INSERT and returns the new id on every dialect.
func (d Dialect) InsertID(ctx context.Context, conn Querier, q string, args ...any) (int64, error) {
	if d == Postgres {
		var id int64
		err := conn.QueryRowContext(ctx, d.Rebind(q)+" RETURNING id", args...).Scan(&id)
		return id, err
	}
	res, err := conn.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
