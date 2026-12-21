package metadata

import (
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

func isComicInfo(name string) bool { return strings.EqualFold(path.Base(name), "ComicInfo.xml") }

// comicDepth is the number of folders around a file. The ComicInfo.xml with the
// fewest is the one that describes the whole comic.
func comicDepth(name string) int { return strings.Count(name, "/") }
