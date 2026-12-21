package library

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/slug"
)

// All SQL fragments are fixed here. Only arguments come from query values.
type bookFilter struct {
	clauses []string
	args    []any
	order   string
}

func (f bookFilter) where() string {
	if len(f.clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.clauses, " AND ")
}

func (f *bookFilter) add(clause string, arg any) {
	f.clauses = append(f.clauses, clause)
	f.args = append(f.args, arg)
}

func parseFilter(raw string, d db.Dialect) (bookFilter, error) {
	var f bookFilter
	q, err := url.ParseQuery(raw)
	if err != nil {
		return f, &InputError{Field: "query", Reason: "invalid URL encoding"}
	}
	if err := f.ids(q); err != nil {
		return f, err
	}
	if err := f.formats(q["format"]); err != nil {
		return f, err
	}
	if q.Has("q") {
		if err := f.search(q.Get("q"), d); err != nil {
			return f, err
		}
	}
	switch q.Get("sort") {
	case "", "title":
	case "newest":
		f.order = "created_at DESC, id DESC"
	case "series":
		if !q.Has("series_id") {
			return f, &InputError{Field: "sort", Reason: "series requires series_id"}
		}
		f.order = "series_index, id"
	default:
		return f, &InputError{Field: "sort", Reason: "must be title, newest or series"}
	}
	return f, nil
}

func (f *bookFilter) ids(q url.Values) error {
	for _, field := range []struct{ name, sql string }{
		{"series_id", "series_id = ?"},
		{"publisher_id", "publisher_id = ?"},
		{"author_id", "EXISTS (SELECT 1 FROM book_authors WHERE book_id = books.id AND author_id = ?)"},
		{"genre_id", "EXISTS (SELECT 1 FROM book_genres WHERE book_id = books.id AND genre_id = ?)"},
	} {
		if !q.Has(field.name) {
			continue
		}
		id, err := strconv.ParseInt(q.Get(field.name), 10, 64)
		if err != nil || id <= 0 || len(q[field.name]) != 1 {
			return &InputError{Field: field.name, Reason: "must be one positive id"}
		}
		f.add(field.sql, id)
	}
	return nil
}

func (f *bookFilter) formats(values []string) error {
	seen := map[string]bool{}
	for _, format := range values {
		if !Format(format).Valid() {
			return &InputError{Field: "format", Reason: "must be epub, pdf, cbz or cbr"}
		}
		if !seen[format] {
			f.args = append(f.args, format)
			seen[format] = true
		}
	}
	if len(seen) > 0 {
		f.clauses = append(f.clauses, "format IN ("+placeholders(len(seen))+")")
	}
	return nil
}

func (f *bookFilter) search(q string, d db.Dialect) error {
	if n := utf8.RuneCountInString(q); n < 2 || n > 100 {
		return &InputError{Field: "q", Reason: "must be 2 to 100 characters"}
	}
	words := strings.Fields(slug.SearchText(q))
	if len(words) == 0 {
		return &InputError{Field: "q", Reason: "must contain letters or digits"}
	}
	// Normalization excludes %, _ and the escape character from each word.
	clause := `search_text LIKE ? ESCAPE '\'`
	if d == db.MySQL {
		clause = `search_text LIKE ? ESCAPE '\\'`
	}
	for _, word := range words[:min(8, len(words))] {
		f.add(clause, "%"+word+"%")
	}
	return nil
}
