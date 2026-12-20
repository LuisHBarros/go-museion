package metadata

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// PDF reads PDF files: the XMP metadata, then the Info dictionary for what the
// XMP does not have, and the image that fills the first page. Only the objects it
// needs are read, so the size of the file does not matter.
type PDF struct{}

// Parse implements Parser. A file that needs a password has empty metadata, and
// so has a damaged or encrypted file of more than pdfMaxWholeBytes.
func (PDF) Parse(ctx context.Context, r io.ReaderAt, size int64) (m *Metadata, err error) {
	defer func() {
		if p := recover(); p != nil { // pdfcpu can panic on hostile files
			m, err = nil, fmt.Errorf("read pdf: panic: %v", p)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, pdfMaxTime)
	defer cancel()
	src := &pdfSource{cancelled: ctx.Err, r: r, size: size}
	doc, err := openPDF(ctx, src)
	if err != nil {
		return nil, fmt.Errorf("read pdf: %w", err)
	}
	defer doc.close()
	m = doc.metadata()
	m.Cover = doc.cover()
	if src.err != nil {
		return nil, fmt.Errorf("read pdf: %w", src.err)
	}
	return m, nil
}

func (d *pdfDoc) metadata() *Metadata {
	var xmp pdfXMP
	if catalog, ok := d.resolve(d.root).(types.Dict); ok {
		if sd, ok := d.resolve(catalog["Metadata"]).(types.StreamDict); ok {
			xmp = parsePDFXMP(d.decode(sd, maxXMLBytes))
		}
	}
	info, _ := d.resolve(d.info).(types.Dict)

	m := &Metadata{
		Title:       pdfTitle(xmp.first("title")),
		Authors:     pdfAuthors(xmp["creator"]),
		Description: pdfText(xmp.first("description")),
		Publisher:   pdfLine(xmp.first("publisher")),
		Language:    pdfLine(xmp.first("language")),
		// The CreationDate of the Info dictionary is when the file was made, not
		// when the book was published, so it is not used.
		PublishedAt: pdfDate(slices.Concat(xmp["publicationDate"], xmp["coverDate"], xmp["date"])),
	}
	if m.Title == "" {
		m.Title = pdfTitle(d.text(info["Title"]))
	}
	if len(m.Authors) == 0 {
		m.Authors = pdfAuthors([]string{d.text(info["Author"])})
	}
	if m.Description == "" {
		m.Description = pdfText(d.text(info["Subject"]))
	}
	for _, id := range slices.Concat(xmp["isbn"], xmp["identifier"]) {
		if m.ISBN = pdfISBN(id); m.ISBN != "" {
			break
		}
	}
	return m
}

// pdfText drops control and undecodable characters and surrounding spaces, and keeps line breaks.
func pdfText(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\r':
			return '\n'
		case r == unicode.ReplacementChar, r != '\n' && r != '\t' && unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// pdfLine is pdfText on a single line.
func pdfLine(s string) string {
	return strings.Join(strings.Fields(pdfText(s)), " ")
}

// pdfJunkTitle matches what programs put in the title when nobody sets it.
var pdfJunkTitle = regexp.MustCompile(`(?i)^(` +
	`(untitled|document|presentation|slide)[ _-]?\d*` +
	`|untitled document|powerpoint presentation` +
	`|microsoft (word|powerpoint|excel|office word|publisher) - .*` +
	`|.*\.(pdf|docx?|rtf|odt|txt|pages|wpd|tex|dvi|e?ps|indd|qx[dp]|pmd|p65|fm|ai|psd|cdr|pptx?|xlsx?|html?|epub|mobi|jpe?g|png|tiff?|tmp)` +
	`)$`)

func pdfTitle(s string) string {
	s = pdfLine(s)
	if pdfJunkTitle.MatchString(s) {
		return ""
	}
	return s
}

var pdfAuthorSeparator = regexp.MustCompile(`(?i)\s*;\s*|\s*,?\s+and\s+|\s*&\s*`)

// pdfAuthors splits each value into names, and removes the repeated ones. It returns
// at most MaxAuthors.
func pdfAuthors(values []string) []string {
	var names []string
	for _, v := range values {
		for _, part := range pdfAuthorSeparator.Split(pdfLine(v), -1) {
			for _, name := range pdfSplitCommas(part) {
				if len(names) == MaxAuthors {
					return names
				}
				if name = strings.Trim(name, " ,"); name != "" && !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
	}
	return names
}

// pdfSplitCommas splits "Ann Lee, Bob Ray" but not "Lee, Ann" nor "Lee, A. B.":
// every part must look like a full name.
func pdfSplitCommas(s string) []string {
	parts := strings.Split(strings.Trim(s, " ,"), ",")
	for _, p := range parts {
		words := strings.Fields(p)
		initials := !slices.ContainsFunc(words, func(w string) bool { return !strings.HasSuffix(w, ".") })
		if len(words) < 2 || initials {
			return []string{s}
		}
	}
	return parts
}

// pdfISBNText also matches bare numbers; the checksum tells whether they are ISBNs.
var pdfISBNText = regexp.MustCompile(`(?i)^\s*(?:urn:)?(?:isbn(?:-?1[03])?[:\s]*)?([\dx\s–-]+)$`)

// pdfISBN returns the ISBN in s as digits and a final X, or "" if s is something
// else or the check digit is wrong.
func pdfISBN(s string) string {
	match := pdfISBNText.FindStringSubmatch(s)
	if match == nil {
		return ""
	}
	isbn := strings.Map(func(r rune) rune {
		if r == 'X' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToUpper(match[1]))
	if !pdfValidISBN(isbn) {
		return ""
	}
	return isbn
}

func pdfValidISBN(s string) bool {
	x := strings.IndexByte(s, 'X')
	sum := 0
	switch len(s) {
	case 10:
		if x >= 0 && x != 9 {
			return false
		}
		for i := range 10 {
			digit := int(s[i] - '0')
			if i == x {
				digit = 10
			}
			sum += (10 - i) * digit
		}
		return sum%11 == 0
	case 13:
		if x >= 0 || !strings.HasPrefix(s, "978") && !strings.HasPrefix(s, "979") {
			return false
		}
		for i := range 13 {
			sum += int(s[i]-'0') * (1 + i%2*2)
		}
		return sum%10 == 0
	}
	return false
}

// pdfDate returns the first value that is an ISO 8601 date, or a year or a month,
// without its time of day.
func pdfDate(values []string) *time.Time {
	for _, v := range values {
		v, _, _ = strings.Cut(strings.TrimSpace(v), "T")
		for _, layout := range []string{time.DateOnly, "2006-01", "2006"} {
			if t, err := time.Parse(layout, v); err == nil && t.Year() >= 1000 {
				return &t
			}
		}
	}
	return nil
}
