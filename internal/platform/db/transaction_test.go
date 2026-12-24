package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// newTestDB opens a fresh SQLite file with one table, items(name TEXT).
func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(t.Context(), `CREATE TABLE items (name TEXT NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	return conn
}

func countItems(t *testing.T, conn *sql.DB) int {
	t.Helper()
	var n int
	if err := conn.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM items`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

func insertItem(ctx context.Context, tx Querier) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO items (name) VALUES (?)`, "a")
	return err
}

func TestWithTransactionCommits(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)

	err := WithTransaction(ctx, conn, nil, func(tx Querier) error {
		return insertItem(ctx, tx)
	})
	if err != nil {
		t.Fatalf("WithTransaction: %v", err)
	}
	if n := countItems(t, conn); n != 1 {
		t.Fatalf("rows after commit = %d, want 1", n)
	}
}

func TestWithTransactionRollsBackOnError(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)
	errBoom := errors.New("boom")

	err := WithTransaction(ctx, conn, nil, func(tx Querier) error {
		if err := insertItem(ctx, tx); err != nil {
			return err
		}
		return errBoom
	})
	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want %v", err, errBoom)
	}
	if n := countItems(t, conn); n != 0 {
		t.Fatalf("rows after rollback = %d, want 0", n)
	}
}

func TestWithTransactionRollsBackOnPanic(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)

	func() {
		defer func() {
			if p := recover(); p != "boom" {
				t.Fatalf("recovered %v, want the panic to propagate as %q", p, "boom")
			}
		}()
		_ = WithTransaction(ctx, conn, nil, func(tx Querier) error {
			if err := insertItem(ctx, tx); err != nil {
				return err
			}
			panic("boom")
		})
	}()

	// With one pooled connection, this also fails (or hangs) if the
	// transaction was left open instead of rolled back.
	if n := countItems(t, conn); n != 0 {
		t.Fatalf("rows after panic = %d, want 0", n)
	}
}

func TestWithTransactionBeginError(t *testing.T) {
	ctx := context.Background()
	conn := newTestDB(t)
	_ = conn.Close()

	called := false
	err := WithTransaction(ctx, conn, nil, func(_ Querier) error {
		called = true
		return nil
	})
	// database/sql's "database is closed" error is unexported, so check
	// that WithTransaction reported the failure as a begin error.
	if err == nil || !strings.HasPrefix(err.Error(), "begin tx: ") {
		t.Fatalf("err = %v, want a \"begin tx: ...\" error", err)
	}
	if called {
		t.Fatal("fn ran although the transaction never began")
	}
}

// That it locks is for the tests of the limits, on Postgres and MySQL.
func TestLockRow(t *testing.T) {
	conn := newTestDB(t)
	const q = `SELECT 1 WHERE 1 = ?`
	if err := SQLite.LockRow(t.Context(), conn, q, 1); err != nil {
		t.Errorf("SQLite needs no lock, but: %v", err)
	}
	// SQLite does not know FOR UPDATE, so a lock that fails must not go unnoticed.
	if err := MySQL.LockRow(t.Context(), conn, q, 1); err == nil {
		t.Error("the lock failed without an error")
	}
}
