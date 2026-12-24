package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go-museion/internal/platform/db"
)

// locks are the statements that take and give back the lock of each dialect. The first
// waits, and returns 1 once it has the lock.
//
// SQLite has none, so only one process should migrate it. Two at once may both read the
// applied versions before either writes. The slower one then fails, for example with
// "table already exists", and is rolled back: the other finishes, and no data is lost.
//
// Postgres has locks per database; the number is arbitrary ("museion" in ASCII). MySQL shares
// their names, of at most 64 characters, between all databases of the server, and wants a
// limit to the wait: an hour, as another migration may well take minutes.
var locks = map[db.Dialect]struct{ take, giveBack string }{
	db.SQLite: {`SELECT 1`, `SELECT 1`},
	db.Postgres: {
		`SELECT CASE WHEN pg_advisory_lock(30809910944558958)::text IS NULL THEN 0 ELSE 1 END`,
		`SELECT pg_advisory_unlock(30809910944558958)`,
	},
	db.MySQL: {
		`SELECT GET_LOCK(CONCAT('museion-migrate-', SHA1(DATABASE())), 3600)`,
		`DO RELEASE_LOCK(CONCAT('museion-migrate-', SHA1(DATABASE())))`,
	},
}

// locked runs fn with the applied versions while no other process migrates the same
// database, unless refuse has something against them. The lock belongs to a connection,
// so fn must use the one it gets.
func (m *Migrator) locked(ctx context.Context, fn func(conn *sql.Conn, applied map[int64]bool) error) (err error) {
	conn, err := m.conn.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	lock := locks[m.dialect]
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, lock.take).Scan(&got); err != nil {
		return fmt.Errorf("lock the migrations: %w", err)
	}
	if got.Int64 != 1 {
		return errors.New("another migration is still running")
	}
	// Also when ctx is done: the pool keeps the connection open, and so its lock.
	defer func() {
		if _, unlockErr := conn.ExecContext(context.WithoutCancel(ctx), lock.giveBack); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("unlock the migrations: %w", unlockErr))
		}
	}()

	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    BIGINT       NOT NULL PRIMARY KEY,
		applied_at VARCHAR(64)  NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	// Read only now: whoever had the lock before may have applied some.
	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return err
	}
	if err := m.refuse(applied); err != nil {
		return err
	}
	return fn(conn, applied)
}
