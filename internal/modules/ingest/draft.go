package ingest

import (
	"cmp"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"go-museion/internal/modules/ingest/metadata"
	"go-museion/internal/modules/library/api"
)

// buildDraft turns meta into a draft the library accepts, whatever the file said.
// The file name fills in what is missing. The caller sets the fields that
// describe the file itself.
func buildDraft(meta *metadata.Metadata, name string) api.BookDraft {
	fromName := parseFilename(name)
	d := api.BookDraft{
		Title:        cleanText(meta.Title, api.MaxTitleLength),
		ISBN:         cleanCode(meta.ISBN, api.MaxISBNLength),
		Description:  cleanText(meta.Description, api.MaxDescriptionLength),
		Language:     cleanCode(meta.Language, api.MaxLanguageLength),
		OriginalName: cleanText(name, api.MaxOriginalNameLength),
		Authors:      cleanNames(meta.Authors),
		Publisher:    cleanText(meta.Publisher, api.MaxNameLength),
		Series:       cleanText(meta.Series, api.MaxNameLength),
		SeriesIndex:  cmp.Or(finite(meta.SeriesIndex), finite(fromName.SeriesIndex)),
		PublishedAt:  storableDate(meta.PublishedAt),
	}
	if d.Title == "" {
		d.Title = cmp.Or(cleanText(fromName.Title, api.MaxTitleLength), "Untitled")
	}
	if d.Series == "" {
		d.Series = cleanText(fromName.Series, api.MaxNameLength)
	}
	if len(d.Authors) == 0 {
		d.Authors = cleanNames(fromName.Authors)
	}
	if d.PublishedAt == nil {
		d.PublishedAt = storableDate(fromName.PublishedAt)
	}
	return d
}

// cleanText removes what a database cannot store, trims s and cuts it to limit
// characters.
func cleanText(s string, limit int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", ""))
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:limit]))
}

// cleanCode is cleanText for values that mean nothing when cut: it drops one
// that is too long.
func cleanCode(s string, limit int) string {
	s = cleanText(s, limit+1)
	if utf8.RuneCountInString(s) > limit {
		return ""
	}
	return s
}

// cleanNames cleans the names of authors and limits how many there are.
func cleanNames(names []string) []string {
	var out []string
	for _, name := range names {
		if len(out) == metadata.MaxAuthors {
			break
		}
		if name = cleanText(name, api.MaxNameLength); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func finite(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

// storableDate drops dates outside the range of a MySQL DATE.
func storableDate(t *time.Time) *time.Time {
	if t == nil || t.Year() < 1000 || t.Year() > 9999 {
		return nil
	}
	return t
}
