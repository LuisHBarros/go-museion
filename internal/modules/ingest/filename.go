package ingest

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go-museion/internal/modules/ingest/metadata"
)

const (
	filenameNumber = `(\d{1,4}(?:\.\d{1,2})?)(?:-\d{1,4}(?:\.\d{1,2})?)?` // "3", "1.5" or "01-03"
	filenameTrim   = " -\u2013,;:"
)

var (
	filenameGroup = regexp.MustCompile(`\([^()]*\)|\[[^\[\]]*\]|\{[^{}]*\}`)
	filenameYear  = regexp.MustCompile(`[(\[]\s*(\d{4})(?:\s*[-\x{2013}]\s*\d{0,4})?\s*[)\]]`)

	filenameVolume     = regexp.MustCompile(`(?i)^(?:volume|vol\.?|v)` + filenameNumber + `$`)
	filenameIssue      = regexp.MustCompile(`(?i)^(?:chapter|chap\.?|ch\.?|#)` + filenameNumber + `$`)
	filenameComicIssue = regexp.MustCompile(`(?i)^c` + filenameNumber + `$`)
	filenameBare       = regexp.MustCompile(`^` + filenameNumber + `$`)
	// filenameWord is a marker separated from its number by a space. A single
	// letter is not one: "Henry V 2".
	filenameWord = regexp.MustCompile(`(?i)^(?:volume|vol\.?|chapter|chap\.?|ch\.?)$`)
)

// parseFilename guesses the metadata of a book from the name of its file, for
// what the file itself does not say: "Series Name v03 (2021).cbz". The title keeps
// the number, so the books of a series can be told apart. It never guesses
// authors, because "A - B" can be an author and a title or the reverse.
func parseFilename(name string) metadata.Metadata {
	stem, comic := splitFilename(name)
	clean := cleanFilename(stem)

	m := metadata.Metadata{Title: clean, PublishedAt: filenamePublishedAt(stem)}
	if m.Title == "" { // only groups or punctuation
		m.Title = stem
	}
	m.Series, m.SeriesIndex = filenameSeries(strings.Fields(clean), comic)
	return m
}

// splitFilename returns the name without directories, extension and characters
// that cannot be stored, and whether the extension is one of a comic.
func splitFilename(name string) (stem string, comic bool) {
	name = strings.ToValidUTF8(name, "")
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name)

	ext := strings.ToLower(path.Ext(name))
	comic = isComicExt(ext)
	// Anything else after a dot is part of the title: "Mr. Robot".
	if comic || ext == ".epub" || ext == ".pdf" {
		name = name[:len(name)-len(ext)]
	}
	return strings.TrimSpace(name), comic
}

// cleanFilename drops the bracketed groups, except for a volume or issue number,
// and turns underscores into spaces.
func cleanFilename(stem string) string {
	s := strings.ReplaceAll(stem, "_", " ")
	for range 4 { // nested groups, with a limit because names are not trusted
		s = filenameGroup.ReplaceAllStringFunc(s, func(group string) string {
			content := strings.Fields(group[1 : len(group)-1])
			if len(content) == 0 {
				return " "
			}
			if _, width := filenameMarker(content, 0, false); width == len(content) {
				return " " + strings.Join(content, " ") + " "
			}
			return " "
		})
	}
	s = strings.Join(strings.Fields(s), " ")
	return strings.Trim(s, filenameTrim)
}

// filenamePublishedAt returns the first day of the first year in brackets.
func filenamePublishedAt(stem string) *time.Time {
	for _, match := range filenameYear.FindAllStringSubmatch(stem, -1) {
		if year, err := strconv.Atoi(match[1]); err == nil && year >= 1400 && year <= 2100 {
			return new(time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC))
		}
	}
	return nil
}

// filenameSeries finds the number of the book in the words of its name. The series
// is what comes before the first number. With several, as in "v03 c012", the index
// is the last one, which is the narrowest. The series can be empty: "Vol. 3".
func filenameSeries(words []string, comic bool) (series string, index float64) {
	first := -1
	for i := 0; i < len(words); i++ {
		value, width := filenameMarker(words, i, comic)
		if width == 0 {
			continue
		}
		if first <= 0 { // a number at the very start does not name a series
			first = i
		}
		index = value
		i += width - 1
	}
	if first < 0 {
		first, index = filenameBareNumber(words, comic)
	}
	return strings.Trim(strings.Join(words[:first], " "), filenameTrim), index
}

// filenameMarker reads a number marked as a volume, chapter or issue, such as
// "v03", "#12" or "Vol. 3", at words[i]. It returns how many words it takes, or 0
// if there is none.
func filenameMarker(words []string, i int, comic bool) (value float64, width int) {
	word := strings.TrimRight(words[i], filenameTrim)
	width = 1
	if filenameWord.MatchString(word) && i+1 < len(words) {
		word += strings.TrimRight(words[i+1], filenameTrim)
		width = 2
	}
	if match := filenameIssue.FindStringSubmatch(word); match != nil {
		return filenameFloat(match[1]), width
	}
	if match := filenameComicIssue.FindStringSubmatch(word); match != nil && comic {
		return filenameFloat(match[1]), width
	}
	match := filenameVolume.FindStringSubmatch(word)
	if match == nil || isYearLike(match[1]) { // "Batman v2016" is a whole series
		return 0, 0
	}
	// Outside of comics "v8" in the middle of a title can be anything.
	if !comic && width == 1 && len(word) == len(words[i]) && !endsFilenamePart(words, i) {
		return 0, 0
	}
	return filenameFloat(match[1]), width
}

// filenameBareNumber finds an unmarked number after the name of a series and
// returns its position, or 0 if there is none. Titles can end in a number too
// ("Fahrenheit 451"), so outside of comics it must start with a zero.
func filenameBareNumber(words []string, comic bool) (position int, value float64) {
	for i := 1; i < len(words); i++ {
		match := filenameBare.FindStringSubmatch(words[i])
		if match == nil || isYearLike(match[1]) || !endsFilenamePart(words, i) {
			continue
		}
		if comic || (len(match[1]) > 1 && match[1][0] == '0') {
			return i, filenameFloat(match[1])
		}
	}
	return 0, 0
}

// endsFilenamePart reports whether words[i] is the last one or is followed by a
// dash or by "of 6".
func endsFilenamePart(words []string, i int) bool {
	if i+1 == len(words) {
		return true
	}
	next := words[i+1]
	return next == "-" || next == "\u2013" || strings.EqualFold(next, "of")
}

// isYearLike reports whether a number is more likely a year: "Blade Runner 2049".
func isYearLike(number string) bool {
	return len(number) == 4 && (number[:2] == "19" || number[:2] == "20")
}

// filenameFloat parses a number that matched filenameNumber, so it cannot fail.
func filenameFloat(number string) float64 {
	value, _ := strconv.ParseFloat(number, 64)
	return value
}
