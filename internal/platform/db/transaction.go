package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// Querier is what *sql.DB and *sql.Tx have in common, so code that takes
// one runs either on the pool or inside a transaction.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Beginner starts transactions: a *sql.DB, or a *sql.Conn to stay on one connection.
type Beginner interface {
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// WithTransaction runs fn in a transaction: it commits if fn returns nil and
// rolls back if fn returns an error or panics. fn gets a Querier, not the
// *sql.Tx, so only WithTransaction can end the transaction.
//
// opts may be nil for the driver's defaults. With
// &sql.TxOptions{Isolation: sql.LevelSerializable} the transaction can fail
// with an error IsSerializationFailure reports; the caller should retry it
// from the start.
func WithTransaction(ctx context.Context, conn Beginner, opts *sql.TxOptions, fn func(tx Querier) error) (err error) {
	tx, err := conn.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// LockRow makes every other transaction that locks the same row wait until tx ends. q
// selects that row, by its key and with ? placeholders. No such row is not an error, and
// locks nothing. On SQLite there is nothing to do: its transactions never overlap.
//
// Call it before anything else in the transaction. MySQL reads everything as it was at the
// first plain SELECT, so after one, it would not see what the others changed meanwhile.
func (d Dialect) LockRow(ctx context.Context, tx Querier, q string, args ...any) error {
	if d == SQLite {
		return nil
	}
	var column any
	err := d.QueryRow(ctx, tx, q+" FOR UPDATE", args...).Scan(&column)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("lock row: %w", err)
	}
	return nil
}

// IsSerializationFailure reports whether err means the database aborted a
// transaction to keep it serializable, so running it again may succeed:
// Postgres serialization_failure or deadlock_detected, MySQL deadlock.
// SQLite needs no case: the pool holds one connection, so its transactions
// never overlap.
func IsSerializationFailure(err error) bool {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == "40001" || pgErr.Code == "40P01"
	}
	if myErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return myErr.Number == 1213 // ER_LOCK_DEADLOCK
	}
	return false
}
