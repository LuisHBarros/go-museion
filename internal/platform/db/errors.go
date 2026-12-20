package db

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Errors Translate returns in place of driver errors: ErrNotFoundOnDB when a query
// found no row, ErrConflictOnDB when a UNIQUE or PRIMARY KEY constraint was
// violated.
var (
	ErrNotFoundOnDB = errors.New("db: data not found")
	ErrConflictOnDB = errors.New("db: data conflict")
)

// Translate maps a database error to one that does not depend on the driver.
// sql.ErrNoRows becomes ErrNotFoundOnDB, and a unique violation becomes
// ErrConflictOnDB with the original error still wrapped. Any other error, and
// nil, is returned unchanged.
func Translate(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFoundOnDB
	case IsUniqueViolation(err):
		return fmt.Errorf("%w: %w", ErrConflictOnDB, err)
	default:
		return err
	}
}

// IsUniqueViolation reports whether err is a UNIQUE or PRIMARY KEY
// constraint violation, on any supported database.
func IsUniqueViolation(err error) bool {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == "23505" // unique_violation
	}
	if myErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return myErr.Number == 1062 // ER_DUP_ENTRY
	}
	if liteErr, ok := errors.AsType[*sqlite.Error](err); ok {
		c := liteErr.Code()
		return c == sqlite3.SQLITE_CONSTRAINT_UNIQUE || c == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
	}
	return false
}

// IsForeignKeyViolation reports whether err is a FOREIGN KEY constraint
// violation, on any supported database: either a row points to one that does not
// exist, or a deleted row is still pointed to.
func IsForeignKeyViolation(err error) bool {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == "23503" // foreign_key_violation
	}
	if myErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		// ER_ROW_IS_REFERENCED_2, ER_NO_REFERENCED_ROW_2
		return myErr.Number == 1451 || myErr.Number == 1452
	}
	if liteErr, ok := errors.AsType[*sqlite.Error](err); ok {
		return liteErr.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY
	}
	return false
}
