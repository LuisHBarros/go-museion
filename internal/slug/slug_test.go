package slug

import (
	"errors"
	"testing"

	"golang.org/x/text/transform"
)

func TestToSlug(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		ordered bool
		want    string
	}{
		{"empty", "", false, ""},
		{"only spaces", "   \t\n ", false, ""},
		{"only punctuation", "?!.,;:", false, ""},
		{"single word", "Museion", false, "museion"},
		{"lowercases", "THE HOBBIT", false, "the-hobbit"},
		{"collapses whitespace", "  The \t Lord\n of   the Rings  ", false, "the-lord-of-the-rings"},
		{"drops punctuation", "Hello, World!", false, "hello-world"},
		{"drops symbols", "Tom & Jerry $ #1", false, "tom-jerry-1"},
		{"keeps digits", "Fahrenheit 451", false, "fahrenheit-451"},
		{"removes accents", "Memórias Póstumas de Brás Cubas", false, "memorias-postumas-de-bras-cubas"},
		{"removes cedilla and tilde", "Coração Ação Niño", false, "coracao-acao-nino"},
		{"hyphen separates words", "Jean-Paul Sartre", false, "jean-paul-sartre"},
		{"dashes separate words", "Guerra e Paz – Volume 1 — Parte 2", false, "guerra-e-paz-volume-1-parte-2"},
		{"repeated hyphens collapse", "a -- b-", false, "a-b"},
		{"digits only", "1984", false, "1984"},
		{"digits mixed with letters", "Catch-22", false, "catch-22"},
		{"apostrophe joins words", "L'Étranger", false, "letranger"},
		{"initials with dots", "J.R.R. Tolkien", false, "jrr-tolkien"},
		{"non-latin letters kept", "Δόξα Мир", false, "δοξα-мир"},

		{"ordered sorts words", "Tolkien J.R.R.", true, "jrr-tolkien"},
		{"ordered ignores comma order", "Tolkien, J.R.R.", true, "jrr-tolkien"},
		{"ordered keeps duplicates", "b a b", true, "a-b-b"},
		{"ordered splits hyphens", "Sartre, Jean-Paul", true, "jean-paul-sartre"},
		{"ordered sorts digits first", "Fahrenheit 451", true, "451-fahrenheit"},
		{"ordered empty", "", true, ""},
		{"unordered keeps order", "Tolkien, J.R.R.", false, "tolkien-jrr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ToSlug(tt.in, tt.ordered); got != tt.want {
				t.Errorf("ToSlug(%q, %v) = %q, want %q", tt.in, tt.ordered, got, tt.want)
			}
		})
	}
}

// Author names written in either order must give the same slug.
func TestToSlugOrderedIsOrderIndependent(t *testing.T) {
	pairs := [][2]string{
		{"J.R.R. Tolkien", "Tolkien, J.R.R."},
		{"Machado de Assis", "Assis, Machado de"},
		{"Gabriel García Márquez", "Márquez, Gabriel García"},
		{"Jean-Paul Sartre", "Sartre, Jean-Paul"},
	}
	for _, p := range pairs {
		a, b := ToSlug(p[0], true), ToSlug(p[1], true)
		if a != b {
			t.Errorf("ToSlug(%q, true) = %q, ToSlug(%q, true) = %q; want equal", p[0], a, p[1], b)
		}
	}
}

func TestToSlugIsIdempotent(t *testing.T) {
	for _, in := range []string{"Memórias Póstumas de Brás Cubas", "Jean-Paul Sartre", "Fahrenheit 451"} {
		for _, ordered := range []bool{false, true} {
			once := ToSlug(in, ordered)
			if twice := ToSlug(once, ordered); twice != once {
				t.Errorf("ToSlug(ToSlug(%q, %v)) = %q, want %q", in, ordered, twice, once)
			}
		}
	}
}

// failingTransformer fails on every call, to reach removeAccents' fallback.
type failingTransformer struct{ transform.NopResetter }

var errTransform = errors.New("transform failed")

func (failingTransformer) Transform(dst, src []byte, atEOF bool) (int, int, error) {
	return 0, 0, errTransform
}

func TestRemoveAccentsFallback(t *testing.T) {
	orig := newAccentRemover
	newAccentRemover = func() transform.Transformer { return failingTransformer{} }
	t.Cleanup(func() { newAccentRemover = orig })

	const in = "Memórias Póstumas"
	if got := removeAccents(in); got != in {
		t.Errorf("removeAccents(%q) = %q, want the input unchanged", in, got)
	}
	// ToSlug still works; the accents just stay.
	if got, want := ToSlug("Coração-Ação 451", false), "coração-ação-451"; got != want {
		t.Errorf("ToSlug with failing transform = %q, want %q", got, want)
	}
}
