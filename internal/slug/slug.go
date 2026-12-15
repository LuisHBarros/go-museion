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
// It lowercases letters, removes accents and drops punctuation, symbols and
// digits. Words are joined by a single hyphen.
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
		return -1
	}, s)
	words := strings.Fields(s)
	if ordered {
		slices.Sort(words)
	}
	return strings.Join(words, "-")
}

func removeAccents(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		return s
	}
	return out
}
