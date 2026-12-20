package metadata

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

const (
	maxZipDirectoryBytes = 2 << 20 // of the list of files at the end of a ZIP
	maxCoverTries        = 3       // images read before giving up on a cover
)

var errTooLarge = errors.New("too large")

// archiveSource reads the file of one Parse call. It fails once cancelled,
// the Err method of a context, returns an error, which stops a Parser wherever it
// is. It remembers if the file could not be read, because parsers ignore the errors
// of the optional parts.
type archiveSource struct {
	cancelled func() error
	r         io.ReaderAt
	err       error // of r
}

func (s *archiveSource) ReadAt(p []byte, off int64) (int, error) {
	if err := s.cancelled(); err != nil {
		return 0, err
	}
	if off < 0 { // from a damaged archive
		return 0, io.ErrUnexpectedEOF
	}
	n, err := s.r.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) && s.err == nil {
		s.err = err
	}
	return n, err
}

// failure returns why the metadata may be incomplete through no fault of the
// file: ctx, which is the one that Parse got, is done, or reading failed.
func (s *archiveSource) failure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.err
}

// zipSource bounds what archive/zip reads to open an archive, because it keeps
// the whole list of files in memory.
type zipSource struct {
	archiveSource
	opened bool
	left   int // bytes that may still be read before the archive is opened
}

func (s *zipSource) ReadAt(p []byte, off int64) (int, error) {
	n, err := s.archiveSource.ReadAt(p, off)
	if s.opened {
		return n, err
	}
	s.left -= n
	if s.left < 0 || zip64Entries(p[:n]) > maxZipDirectoryBytes {
		return 0, errTooLarge
	}
	return n, err
}

// zip64Entries returns how many files a ZIP64 end of directory record claims, or
// 0 if b is something else. archive/zip allocates memory for that many.
func zip64Entries(b []byte) uint64 {
	if len(b) < 40 || !bytes.HasPrefix(b, []byte("PK\x06\x06")) {
		return 0
	}
	return binary.LittleEndian.Uint64(b[32:])
}

// zipFiles returns the first maxArchiveEntries files of a ZIP archive, and the
// source they are read from.
func zipFiles(ctx context.Context, r io.ReaderAt, size int64) ([]*zip.File, *zipSource, error) {
	src := &zipSource{archiveSource: archiveSource{cancelled: ctx.Err, r: r}, left: maxZipDirectoryBytes}
	zr, err := zip.NewReader(src, size)
	if err != nil {
		return nil, nil, fmt.Errorf("opening zip: %w", err)
	}
	src.opened = true
	return zr.File[:min(len(zr.File), maxArchiveEntries)], src, nil
}

// readZipCover reads an image, which must not be empty or too large.
func readZipCover(f *zip.File) ([]byte, error) {
	if f.UncompressedSize64 > maxCoverBytes {
		return nil, errTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return readCover(rc)
}

func readCover(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxCoverBytes+1))
	switch {
	case err != nil:
		return nil, err
	case len(data) == 0:
		return nil, io.ErrUnexpectedEOF
	case len(data) > maxCoverBytes:
		return nil, errTooLarge
	}
	return data, nil
}

func readZipXML(f *zip.File) []byte {
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	return readXML(rc)
}

// readXML reads the first maxXMLBytes of a document. It returns what it could
// read, since the start of a document is still useful.
func readXML(r io.Reader) []byte {
	data, err := io.ReadAll(io.LimitReader(r, maxXMLBytes))
	if err != nil || len(data) == maxXMLBytes {
		data = data[:bytes.LastIndexByte(data, '>')+1] // not inside a character
	}
	return data
}

// isCoverFile tells whether the covers package can decode the image name.
func isCoverFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

var xmlEncoding = regexp.MustCompile(`^\s*<\?xml[^>]*\sencoding\s*=\s*["']([^"']*)["']`)

var xmlCharmaps = map[string]*charmap.Charmap{
	"iso-8859-1":   charmap.Windows1252, // a superset, and what is usually meant
	"latin1":       charmap.Windows1252,
	"us-ascii":     charmap.Windows1252,
	"windows-1252": charmap.Windows1252,
	"cp1252":       charmap.Windows1252,
	"iso-8859-2":   charmap.ISO8859_2,
	"iso-8859-15":  charmap.ISO8859_15,
	"windows-1250": charmap.Windows1250,
	"windows-1251": charmap.Windows1251,
	"koi8-r":       charmap.KOI8R,
}

// xmlToUTF8 converts a document to UTF-8. Bytes in an encoding it does not know
// become U+FFFD.
func xmlToUTF8(data []byte) []byte {
	if bytes.HasPrefix(data, []byte("\xff\xfe")) || bytes.HasPrefix(data, []byte("\xfe\xff")) {
		// The decoder replaces what is invalid, so it does not fail.
		out, _ := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(data)
		return out
	}
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	name := "utf-8"
	if m := xmlEncoding.FindSubmatch(data[:min(len(data), 1024)]); m != nil {
		name = strings.ToLower(string(m[1]))
	}
	cm := xmlCharmaps[name]
	if cm == nil && name == "utf-8" && !utf8.Valid(data) {
		cm = charmap.Windows1252
	}
	if cm == nil {
		return bytes.ToValidUTF8(data, []byte("\ufffd"))
	}
	out, _ := cm.NewDecoder().Bytes(data) // a charmap decodes any byte
	return out
}

// newXMLDecoder returns a lenient decoder for a document in any encoding.
func newXMLDecoder(data []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(xmlToUTF8(data)))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	return d
}

// xmlText reads up to the end of the element whose start was just read. It keeps
// the tags of elements inside it, for plainText.
func xmlText(d *xml.Decoder) (string, error) {
	var b strings.Builder
	for depth := 0; ; {
		token, err := d.Token()
		if err != nil {
			return "", err
		}
		switch t := token.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			depth++
			b.WriteString("<" + t.Name.Local + ">")
		case xml.EndElement:
			if depth == 0 {
				return b.String(), nil
			}
			depth--
			b.WriteString("</" + t.Name.Local + ">")
		}
	}
}

// cleanLine trims s and makes every run of spaces and line breaks one space. Text
// that could not be decoded is dropped.
func cleanLine(s string) string {
	if strings.ContainsRune(s, utf8.RuneError) {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

var (
	// Where something to ignore starts. This and the other patterns must not look
	// ahead further than they match, or they take quadratic time.
	htmlIgnored = regexp.MustCompile(`(?i)<!--|<style\b|<script\b`)
	htmlStyle   = regexp.MustCompile(`(?i)</style\s*>`)
	htmlScript  = regexp.MustCompile(`(?i)</script\s*>`)
	htmlComment = regexp.MustCompile(`-->`)
	htmlInline  = regexp.MustCompile(`(?i)</?(?:a|abbr|b|em|font|i|s|small|span|strong|sub|sup|u)(?:\s[^>]*)?>`)
	htmlTag     = regexp.MustCompile(`<[/!?]?[a-zA-Z][^>]*>`)
)

// plainText turns HTML into one line of text.
func plainText(s string) string {
	s = dropIgnoredHTML(s)
	s = htmlInline.ReplaceAllString(s, "")
	s = htmlTag.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}

// dropIgnoredHTML replaces comments, styles and scripts with a space. What is never
// closed stays.
func dropIgnoredHTML(s string) string {
	var b strings.Builder
	open := map[*regexp.Regexp]bool{} // ends that are nowhere in the rest of s
	for {
		start := htmlIgnored.FindStringIndex(s)
		if start == nil {
			b.WriteString(s)
			return b.String()
		}
		end := htmlComment
		switch strings.ToLower(s[start[0]:start[1]]) {
		case "<style":
			end = htmlStyle
		case "<script":
			end = htmlScript
		}
		var closed []int
		if !open[end] {
			closed = end.FindStringIndex(s[start[1]:])
		}
		if closed == nil {
			open[end] = true
			b.WriteString(s[:start[1]])
			s = s[start[1]:]
			continue
		}
		b.WriteString(s[:start[0]] + " ")
		s = s[start[1]+closed[1]:]
	}
}

// uniqueNames cleans names and drops the empty and repeated ones, in any case. It
// returns at most MaxAuthors.
func uniqueNames(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, name := range names {
		if len(out) == MaxAuthors {
			break
		}
		name = cleanLine(name)
		key := strings.ToLower(name)
		if name != "" && !seen[key] {
			seen[key] = true
			out = append(out, name)
		}
	}
	return out
}

var (
	leadingNumber = regexp.MustCompile(`^#?(\d+(?:\.\d+)?|\.\d+)`)
	fraction      = regexp.MustCompile(`^#?(\d{1,9})/(\d{1,9})$`)
)

// seriesNumber reads numbers such as "3", "1.5", "1/2" and "12.AU" (12). It
// returns 0 if s has none, as for the "-1" that some programs write for unknown.
func seriesNumber(s string) float64 {
	s = strings.TrimSpace(s)
	if m := fraction.FindStringSubmatch(s); m != nil {
		a, _ := strconv.Atoi(m[1]) // the pattern only matches short numbers
		b, _ := strconv.Atoi(m[2])
		if b != 0 {
			return float64(a) / float64(b)
		}
	}
	m := leadingNumber.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil { // out of range
		return 0
	}
	return n
}

// publicationDate returns nil for the years 1 and 101, which programs write when
// they do not know the date, and for any other unlikely year.
func publicationDate(year int, month time.Month, day int) *time.Time {
	if year < 1000 || year > 9999 {
		return nil
	}
	t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return &t
}
