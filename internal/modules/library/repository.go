package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	authapi "go-museion/internal/modules/auth/api"
	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

// Errors callers can check for with errors.Is:
//   - ErrNotFound: nothing has the requested id.
//   - ErrExists: another row already has the slug or, for a book, the storage key
//     or the hash.
//   - ErrInUse: a book still refers to the row, so it cannot be deleted.
//   - ErrUnknownReference: a book refers to an author, genre, series or
//     publisher that does not exist.
var (
	ErrNotFound         = api.ErrNotFound
	ErrExists           = api.ErrExists
	ErrInUse            = errors.New("library: still used by a book")
	ErrUnknownReference = errors.New("library: unknown author, genre, series or publisher")
)

// Repository reads and writes the rows of one table. It does not validate or
// normalize what it is given; that is up to Catalog.
type Repository[T any] struct {
	db     db.Querier
	d      db.Dialect
	t      *table[T]
	filter bookFilter
}

// newRepository returns a Repository that runs its queries on conn, which is
// either the connection pool or a transaction from db.WithTransaction. Create and
// Update can run several statements, so they need the transaction.
func newRepository[T any](conn db.Querier, d db.Dialect, t *table[T]) *Repository[T] {
	return &Repository[T]{db: conn, d: d, t: t}
}

// Create inserts item with its links and returns the generated id.
func (r *Repository[T]) Create(ctx context.Context, item *T) (int64, error) {
	q := "INSERT INTO " + r.t.name + " (" + strings.Join(r.t.columns, ", ") + ") VALUES (" + placeholders(len(r.t.columns)) + ")"
	id, err := r.d.InsertID(ctx, r.db, q, r.t.values(item)...)
	if err != nil {
		return 0, r.writeError("create", err)
	}
	if err := r.insertLinks(ctx, id, item); err != nil {
		return 0, err
	}
	if r.t.name == "books" {
		return id, r.refreshSearch(ctx, id)
	}
	return id, nil
}

// Update replaces every column of the row with this id except the fixed ones of
// the table, and its links. It does nothing to the columns if the row does not exist.
func (r *Repository[T]) Update(ctx context.Context, id int64, item *T) error {
	q := r.d.Rebind("UPDATE " + r.t.name + " SET " + strings.Join(r.t.columns[r.t.fixed:], " = ?, ") + " = ? WHERE id = ?")
	if _, err := r.db.ExecContext(ctx, q, append(r.t.values(item)[r.t.fixed:], id)...); err != nil {
		return r.writeError("update", err)
	}
	for _, l := range r.t.links {
		q := r.d.Rebind("DELETE FROM " + l.table + " WHERE book_id = ?")
		if _, err := r.db.ExecContext(ctx, q, id); err != nil {
			return fmt.Errorf("clear %s: %w", l.table, err)
		}
	}
	if err := r.insertLinks(ctx, id, item); err != nil {
		return err
	}
	return r.refreshSearch(ctx, id)
}

// Delete removes the row with this id. It returns ErrNotFound when there is none
// and ErrInUse when a book still refers to it.
func (r *Repository[T]) Delete(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, r.d.Rebind("DELETE FROM "+r.t.name+" WHERE id = ?"), id)
	if db.IsForeignKeyViolation(err) {
		return ErrInUse
	}
	if err != nil {
		return fmt.Errorf("delete from %s: %w", r.t.name, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete from %s: %w", r.t.name, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Get returns the row with this id, or ErrNotFound.
func (r *Repository[T]) Get(ctx context.Context, id int64) (*T, error) {
	item, err := r.getRow(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := r.loadLinks(ctx, []*T{item}); err != nil {
		return nil, err
	}
	return item, nil
}

func (r *Repository[T]) getRow(ctx context.Context, id int64) (*T, error) {
	item := new(T)
	err := r.db.QueryRowContext(ctx, r.d.Rebind(r.selectFrom()+" WHERE id = ?"), id).Scan(r.t.dests(item)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query %s by id: %w", r.t.name, err)
	}
	return item, nil
}

// idBySlug returns the id of the row with this slug, or ErrNotFound. The table must
// have a slug column with unique values.
func (r *Repository[T]) idBySlug(ctx context.Context, slug string) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx, r.d.Rebind("SELECT id FROM "+r.t.name+" WHERE slug = ?"), slug).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("query %s by slug: %w", r.t.name, err)
	}
	return id, nil
}

// List returns at most limit rows in alphabetical order, skipping the first offset.
func (r *Repository[T]) List(ctx context.Context, limit, offset int) ([]*T, error) {
	items, err := r.listRows(ctx, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", r.t.name, err)
	}
	// Only now that listRows closed its rows: SQLite has a single connection,
	// so a query inside the loop would wait for it forever.
	if err := r.loadLinks(ctx, items); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository[T]) listRows(ctx context.Context, limit, offset int) ([]*T, error) {
	// LOWER, because only MySQL ignores case when sorting by default.
	order := r.filter.order
	if order == "" {
		order = "LOWER(" + r.t.orderBy + "), id"
	}
	q := r.d.Rebind(r.selectFrom() + r.filter.where() + " ORDER BY " + order + " LIMIT ? OFFSET ?")
	rows, err := r.db.QueryContext(ctx, q, append(r.filter.args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var items []*T
	for rows.Next() {
		item := new(T)
		if err := rows.Scan(r.t.dests(item)...); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Count returns how many rows the table has.
func (r *Repository[T]) Count(ctx context.Context) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx, r.d.Rebind("SELECT COUNT(*) FROM "+r.t.name+r.filter.where()), r.filter.args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count %s: %w", r.t.name, err)
	}
	return n, nil
}

func (r *Repository[T]) selectFrom() string {
	return "SELECT id, " + strings.Join(r.t.columns, ", ") + " FROM " + r.t.name
}

// ---- links ----

func (r *Repository[T]) insertLinks(ctx context.Context, id int64, item *T) error {
	for _, l := range r.t.links {
		q := r.d.Rebind("INSERT INTO " + l.table + " (book_id, " + l.column + ", position) VALUES (?, ?, ?)")
		for position, target := range *l.ids(item) {
			if _, err := r.db.ExecContext(ctx, q, id, target, position); err != nil {
				return r.writeError("link", err)
			}
		}
	}
	return nil
}

// loadLinks fills in the linked ids of items, with one query per link table.
func (r *Repository[T]) loadLinks(ctx context.Context, items []*T) error {
	if len(items) == 0 {
		return nil
	}
	for _, l := range r.t.links {
		if err := r.loadLink(ctx, l, items); err != nil {
			return fmt.Errorf("load %s: %w", l.table, err)
		}
	}
	return nil
}

func (r *Repository[T]) loadLink(ctx context.Context, l link[T], items []*T) error {
	ids := make([]any, len(items))
	byID := make(map[int64]*T, len(items))
	for i, item := range items {
		id := *r.t.id(item)
		ids[i] = id
		byID[id] = item
		if l.authorNames != nil {
			*l.authorNames(item) = []string{}
		}
	}
	query := "SELECT book_id, " + l.column + " FROM " + l.table
	if l.authorNames != nil {
		query = "SELECT book_id, author_id, a.name FROM book_authors JOIN authors a ON a.id = author_id"
	}
	q := r.d.Rebind(query +
		" WHERE book_id IN (" + placeholders(len(ids)) + ") ORDER BY book_id, position")
	rows, err := r.db.QueryContext(ctx, q, ids...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var owner, target int64
		var name string
		dests := []any{&owner, &target}
		if l.authorNames != nil {
			dests = append(dests, &name)
		}
		if err := rows.Scan(dests...); err != nil {
			return err
		}
		targets := l.ids(byID[owner])
		*targets = append(*targets, target)
		if l.authorNames != nil {
			names := l.authorNames(byID[owner])
			*names = append(*names, name)
		}
	}
	return rows.Err()
}

// writeError maps the constraint violations an INSERT or UPDATE can cause.
func (r *Repository[T]) writeError(op string, err error) error {
	switch {
	case db.IsUniqueViolation(err):
		return ErrExists
	case db.IsForeignKeyViolation(err):
		return ErrUnknownReference
	default:
		return fmt.Errorf("%s %s: %w", op, r.t.name, err)
	}
}

// ---- summaries ----

// querySummaries returns the books with these ids, without their authors.
func querySummaries(ctx context.Context, conn db.Querier, d db.Dialect, ids []int64) (map[int64]*api.BookSummary, error) {
	sign := authapi.ReaderSigner(ctx)
	q := d.Rebind("SELECT id, uid, title, slug, format, cover_key FROM books WHERE id IN (" + placeholders(len(ids)) + ")")
	rows, err := conn.QueryContext(ctx, q, anys(ids)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	books := make(map[int64]*api.BookSummary, len(ids))
	for rows.Next() {
		b := &api.BookSummary{Authors: []string{}}
		var uid, coverKey string
		if err := rows.Scan(&b.ID, &uid, &b.Title, &b.Slug, &b.Format, &coverKey); err != nil {
			return nil, err
		}
		if coverKey != "" && sign != nil {
			b.CoverURL = sign(b.ID, uid, "cover")
		}
		books[b.ID] = b
	}
	return books, rows.Err()
}

// loadAuthorNames fills in the authors of books, which has the books with these ids.
func loadAuthorNames(ctx context.Context, conn db.Querier, d db.Dialect, ids []int64, books map[int64]*api.BookSummary) error {
	q := d.Rebind("SELECT ba.book_id, a.name FROM book_authors ba JOIN authors a ON a.id = ba.author_id" +
		" WHERE ba.book_id IN (" + placeholders(len(ids)) + ") ORDER BY ba.book_id, ba.position")
	rows, err := conn.QueryContext(ctx, q, anys(ids)...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		if b, ok := books[id]; ok { // it can be added between the two queries
			b.Authors = append(b.Authors, name)
		}
	}
	return rows.Err()
}

func anys(ids []int64) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// placeholders returns n question marks separated by commas.
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// searchRows selects at most 500 books before joining authors so a page
// boundary never splits the authors of a book. The predicate is internal SQL.
func (r *Repository[T]) searchRows(ctx context.Context, where string, args ...any) (*sql.Rows, error) {
	const query = `SELECT b.id, b.title, COALESCE(s.name,''), COALESCE(p.name,''), COALESCE(a.name,'')
 FROM (SELECT id,title,series_id,publisher_id FROM books WHERE `
	const joins = ` ORDER BY id LIMIT 500) b
 LEFT JOIN series s ON b.series_id=s.id
 LEFT JOIN publishers p ON b.publisher_id=p.id
 LEFT JOIN book_authors ba ON b.id=ba.book_id
 LEFT JOIN authors a ON a.id=ba.author_id
 ORDER BY b.id,ba.position`
	return r.db.QueryContext(ctx, r.d.Rebind(query+where+joins), args...)
}
