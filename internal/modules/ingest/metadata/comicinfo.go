package metadata

import (
	"cmp"
	"encoding/xml"
	"path"
	"strconv"
	"strings"
	"time"
)

// parseComicInfo reads a ComicInfo.xml document as far as it is well-formed.
func parseComicInfo(data []byte) *Metadata {
	fields := comicInfoFields(data)
	m := &Metadata{
		Title:       cleanLine(fields["Title"]),
		Description: plainText(fields["Summary"]),
		Language:    cleanLine(fields["LanguageISO"]),
		Authors:     uniqueNames(strings.Split(fields["Writer"]+","+fields["Penciller"], ",")),
		Publisher:   cleanLine(fields["Publisher"]),
		Series:      cleanLine(fields["Series"]),
		PublishedAt: comicDate(fields["Year"], fields["Month"], fields["Day"]),
	}
	if m.Series != "" {
		m.SeriesIndex = seriesNumber(fields["Number"])
	}
	return m
}

// comicInfoFields returns the text of the elements that parseComicInfo uses.
func comicInfoFields(data []byte) map[string]string {
	fields := map[string]string{}
	d := newXMLDecoder(data)
	for {
		token, err := d.Token()
		if err != nil {
			return fields
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch name := start.Name.Local; name {
		case "Title", "Series", "Number", "Summary", "Writer", "Penciller",
			"Publisher", "Year", "Month", "Day", "LanguageISO":
			text, err := xmlText(d)
			if err != nil {
				return fields
			}
			fields[name] = text
		}
	}
}

// comicDate uses January for a month that is missing or invalid, and the 1st for
// such a day. Without a year it returns nil.
func comicDate(year, month, day string) *time.Time {
	y, mo, d := comicNumber(year), comicNumber(month), comicNumber(day)
	if mo < 1 || mo > 12 {
		mo, d = 1, 1
	}
	if d < 1 || d > time.Date(y, time.Month(mo)+1, 0, 0, 0, 0, 0, time.UTC).Day() {
		d = 1
	}
	return publicationDate(y, time.Month(mo), d)
}

// comicNumber returns -1, as ComicInfo.xml does, for a number that is not known.
func comicNumber(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return -1
	}
	return n
}

// comicPath cleans the path of a file in a comic archive. It returns "" for files
// that are not part of the comic: hidden ones, those that macOS adds, and those
// outside the archive.
func comicPath(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if strings.HasSuffix(name, "/") {
		return ""
	}
	name = path.Clean(name)
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || part == "__MACOSX" {
			return ""
		}
	}
	return name
}

func isComicInfo(name string) bool { return strings.EqualFold(path.Base(name), "ComicInfo.xml") }

// comicDepth is the number of folders around a file. The ComicInfo.xml with the
// fewest is the one that describes the whole comic.
func comicDepth(name string) int { return strings.Count(name, "/") }

// comparePages orders file names as a reader does: "2.jpg" before "10.jpg", in
// any case, and a folder before the ones whose names continue its own.
func comparePages(a, b string) int {
	x, y := pageKey(a), pageKey(b)
	for x != "" && y != "" {
		nx, ny := digits(x), digits(y)
		if nx == "" || ny == "" {
			if x[0] != y[0] {
				return cmp.Compare(x[0], y[0])
			}
			x, y = x[1:], y[1:]
			continue
		}
		if c := compareDigits(nx, ny); c != 0 {
			return c
		}
		x, y = x[len(nx):], y[len(ny):]
	}
	return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(a, b))
}

func pageKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "/", "\x00")
}

// digits returns the digits that s begins with.
func digits(s string) string {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return s[:i]
		}
	}
	return s
}

// compareDigits compares two numbers of any length.
func compareDigits(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
}
