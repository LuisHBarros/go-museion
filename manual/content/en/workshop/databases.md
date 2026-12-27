# Three databases, one SQL

SQLite, PostgreSQL and MySQL run the same queries. Here are the few rules that make this work, and the one that SQLite cannot teach you.

## Write ? and go through the Dialect

`db.Dialect`, in `internal/platform/db/dialect.go`, is the name of the database in use. Write each query as a constant with `?` placeholders, and run it through the dialect:

```go
err := r.d.QueryRow(ctx, r.db,
	`SELECT COUNT(*) FROM bookmarks WHERE user_id = ? AND book_id = ?`,
	userID, bookID).Scan(&n)
```

On PostgreSQL, `Rebind` turns the marks into `$1` and `$2`. Use `InsertID` to get a new id and `Upsert` for insert-or-update, because the three do those differently. A lint rule, `constantSQL`, refuses a query that is built from parts.

## Transactions

`db.WithTransaction` commits when your function returns nil, and rolls back on an error or a panic. Your function gets a `tx`. Use it for every query inside.

Reaching for the pool instead is worst on SQLite. The pool has one connection, the transaction holds it, and your query waits for it.

## Lock first

A limit such as "1,000 bookmarks in a book" is a count followed by an insert. Two requests can both count 999. This is the answer, in `reading/bookmark_repository.go`:

```go
func (r *Repository) CountBookmarksForUpdate(ctx context.Context, userID, bookID int64) (int64, error) {
	if err := r.d.LockRow(ctx, r.db, `SELECT id FROM users WHERE id = ?`, userID); err != nil {
		return 0, err
	}
	return r.CountBookmarks(ctx, userID, bookID)
}
```

`LockRow` adds `FOR UPDATE`, so a second request of the same user waits until the first commits. It must be the **first** statement of the transaction. MySQL fixes what a transaction sees at its first plain `SELECT`, so a lock taken later protects an old count.

## Check in the write

The other way is to put the condition in the statement that writes. The cover worker saves its job only if nothing changed since it read it:

```go
"UPDATE cover_jobs SET attempts = ?, next_attempt_at = ?, last_error = ? WHERE attempts = ? AND " + ofBook
```

`ofBook` also checks the book's `uid`, because SQLite can give a deleted id to the next book.

## Times

Use `db.Now()`, never `time.Now().UTC()`. It cuts the time to microseconds, which is what all three keep. Otherwise the time you return after a save differs from the one you read later.

## Migrations

A schema change is an up file and a down file with the same number, three times:

```text
migrations/sqlite/0020_thing.up.sql
migrations/sqlite/0020_thing.down.sql
migrations/postgres/...
migrations/mysql/...
```

Take the next free number. The files are built into the binary. The server never migrates by itself, so run `make migrate-up` or it refuses to start.

## Why SQLite hides race bugs

SQLite gets one connection, so its transactions never overlap. `LockRow` does nothing there. Code with no lock at all passes every test on SQLite and fails on the other two.

So a test for a limit uses `dbtest.Race`, which fires many requests at once, and you must run it on a server too. `TestBookmarkLimitRace` in `reading` is a good one to copy. [Tests](tests.md) shows how.
