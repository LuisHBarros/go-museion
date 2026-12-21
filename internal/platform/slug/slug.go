// Package slug turns titles and names into text that is safe to use in URLs.
package slug

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// ToSlug converts s into a URL-friendly slug.
//
// It lowercases letters, removes accents and keeps digits, since numbers are
// part of many titles ("Fahrenheit 451" gives "fahrenheit-451"). Hyphens and
// other dashes separate words, so "Jean-Paul Sartre" gives "jean-paul-sartre".
// Other punctuation and symbols are dropped. Words are joined by a single
// hyphen.
//
// If ordered is true, the words are sorted alphabetically before joining, so
// the same slug is produced regardless of word order. This is useful for
// author names, which may be written as "J.R.R. Tolkien" or "Tolkien, J.R.R.".
// Both produce "jrr-tolkien".
func ToSlug(s string, ordered bool) string {
	s = strings.ToLower(removeAccents(s))
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			return r
		}
		if unicode.Is(unicode.Pd, r) { // hyphen, en dash, em dash...
			return ' '
		}
		return -1
	}, s)
	words := strings.Fields(s)
	if ordered {
		slices.Sort(words)
	}
	return strings.Join(words, "-")
}

// newAccentRemover builds the transformer used by removeAccents. A chain keeps
// state, so each call gets a new one. Tests replace it to reach the fallback,
// since the x/text normalizers do not fail on any input.
var newAccentRemover = func() transform.Transformer {
	return transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
}

// removeAccents strips combining marks (é becomes e). If the transform fails,
// it returns s unchanged rather than losing the text.
func removeAccents(s string) string {
	out, _, err := transform.String(newAccentRemover(), s)
	if err != nil {
		return s
	}
	return out
}

// SearchText lowercases and separates words at punctuation, retaining Unicode
// letters and numbers. Query words and stored metadata use the same rules.
func SearchText(s string) string {
	words := strings.FieldsFunc(strings.ToLower(removeAccents(s)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return strings.Join(words, " ")
}
