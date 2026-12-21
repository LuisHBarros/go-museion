package library

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"time"
)

// table tells Repository how T is stored. The names in it become part of the SQL
// text, so they must be constants, never input.
type table[T any] struct {
	name    string
	orderBy string
	// columns are all columns but id, starting with the fixed ones: those that
	// Repository.Update leaves as they are.
	columns []string
	fixed   int
	values  func(*T) []any // one per column, in the same order
	dests   func(*T) []any // where to scan id and then every column
	id      func(*T) *int64
	links   []link[T]
}

// link is a many-to-many table between books and another table.
type link[T any] struct {
	table  string
	column string // points to the other table; book_id points to the book
	ids    func(*T) *[]int64
}

// utc scans a timestamp into t in UTC. Postgres returns the zone of the server's
// machine, and the other databases UTC.
type utc struct{ t *time.Time }

// Scan implements sql.Scanner.
func (u utc) Scan(src any) error {
	t, ok := src.(time.Time)
	if !ok {
		return fmt.Errorf("library: cannot scan %T as a time", src)
	}
	*u.t = t.UTC()
	return nil
}

// nullable stores an empty string as NULL.
type nullable struct{ s *string }

// Value implements driver.Valuer.
func (n nullable) Value() (driver.Value, error) {
	if *n.s == "" {
		return nil, nil
	}
	return *n.s, nil
}

// Scan implements sql.Scanner.
func (n nullable) Scan(src any) error {
	var v sql.NullString
	err := v.Scan(src)
	*n.s = v.String
	return err
}

var authorsTable = &table[Author]{
	name:    "authors",
	orderBy: "name",
	columns: []string{"created_at", "updated_at", "name", "slug", "image", "nationality"},
	fixed:   1,
	values: func(a *Author) []any {
		return []any{a.CreatedAt, a.UpdatedAt, a.Name, a.Slug, a.Image, a.Nationality}
	},
	dests: func(a *Author) []any {
		return []any{&a.ID, utc{&a.CreatedAt}, utc{&a.UpdatedAt}, &a.Name, &a.Slug, &a.Image, &a.Nationality}
	},
	id: func(a *Author) *int64 { return &a.ID },
}

var genresTable = &table[Genre]{
	name:    "genres",
	orderBy: "name",
	columns: []string{"created_at", "updated_at", "name", "slug", "description"},
	fixed:   1,
	values: func(g *Genre) []any {
		return []any{g.CreatedAt, g.UpdatedAt, g.Name, g.Slug, g.Description}
	},
	dests: func(g *Genre) []any {
		return []any{&g.ID, utc{&g.CreatedAt}, utc{&g.UpdatedAt}, &g.Name, &g.Slug, &g.Description}
	},
	id: func(g *Genre) *int64 { return &g.ID },
}

var publishersTable = &table[Publisher]{
	name:    "publishers",
	orderBy: "name",
	columns: []string{"created_at", "updated_at", "name", "slug", "logo"},
	fixed:   1,
	values: func(p *Publisher) []any {
		return []any{p.CreatedAt, p.UpdatedAt, p.Name, p.Slug, p.Logo}
	},
	dests: func(p *Publisher) []any {
		return []any{&p.ID, utc{&p.CreatedAt}, utc{&p.UpdatedAt}, &p.Name, &p.Slug, &p.Logo}
	},
	id: func(p *Publisher) *int64 { return &p.ID },
}

var seriesTable = &table[Series]{
	name:    "series",
	orderBy: "name",
	columns: []string{"created_at", "updated_at", "name", "slug"},
	fixed:   1,
	values: func(s *Series) []any {
		return []any{s.CreatedAt, s.UpdatedAt, s.Name, s.Slug}
	},
	dests: func(s *Series) []any {
		return []any{&s.ID, utc{&s.CreatedAt}, utc{&s.UpdatedAt}, &s.Name, &s.Slug}
	},
	id: func(s *Series) *int64 { return &s.ID },
}

var booksTable = &table[Book]{
	name:    "books",
	orderBy: "sort_title",
	columns: []string{
		"created_at", "sha256", "size_bytes", "original_name", "cover_key",
		"storage_backend", "cover_backend",
		"updated_at", "title", "sort_title", "slug", "isbn", "description", "language",
		"format", "storage_key", "series_id", "series_index", "publisher_id", "published_at",
	},
	fixed: 7, // the file, the cover and their backends: no client sets them
	values: func(b *Book) []any {
		return []any{
			b.CreatedAt,
			nullable{&b.SHA256},
			b.SizeBytes, b.OriginalName, b.CoverKey,
			b.StorageBackend, b.CoverBackend,
			b.UpdatedAt, b.Title, b.SortTitle, b.Slug, b.ISBN, b.Description, b.Language,
			b.Format, b.StorageKey, b.SeriesID, b.SeriesIndex, b.PublisherID, b.PublishedAt,
		}
	},
	dests: func(b *Book) []any {
		return []any{
			&b.ID,
			utc{&b.CreatedAt},
			nullable{&b.SHA256},
			&b.SizeBytes, &b.OriginalName, &b.CoverKey,
			&b.StorageBackend, &b.CoverBackend,
			utc{&b.UpdatedAt},
			&b.Title, &b.SortTitle, &b.Slug, &b.ISBN, &b.Description, &b.Language,
			&b.Format, &b.StorageKey, &b.SeriesID, &b.SeriesIndex, &b.PublisherID, &b.PublishedAt,
		}
	},
	id: func(b *Book) *int64 { return &b.ID },
	links: []link[Book]{
		{table: "book_authors", column: "author_id", ids: func(b *Book) *[]int64 { return &b.AuthorIDs }},
		{table: "book_genres", column: "genre_id", ids: func(b *Book) *[]int64 { return &b.GenreIDs }},
	},
}
