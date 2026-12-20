package metadata

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strings"
	"time"
)

const (
	maxOPFElements = 2000              // of the metadata of one book
	maxOPFImages   = maxArchiveEntries // of one manifest
)

// EPUB reads the OPF package document of an EPUB file.
type EPUB struct{}

// Parse implements Parser.
func (EPUB) Parse(ctx context.Context, r io.ReaderAt, size int64) (*Metadata, error) {
	files, src, err := zipFiles(ctx, r, size)
	if err != nil {
		return nil, err
	}
	m := &Metadata{}
	if opf := findOPF(files); opf != nil {
		doc := parseOPFDocument(readZipXML(opf))
		m = doc.metadata()
		m.Cover = doc.readCover(files, path.Dir(opf.Name))
	}
	if err := src.failure(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

// findOPF follows META-INF/container.xml. If that is broken, it returns the first
// OPF file. It returns nil if there is none.
func findOPF(files []*zip.File) *zip.File {
	if c := findZipFile(files, "META-INF/container.xml"); c != nil {
		if f := resolveHref(files, ".", opfPath(readZipXML(c))); f != nil {
			return f
		}
	}
	for _, f := range files {
		if strings.EqualFold(path.Ext(f.Name), ".opf") && fs.ValidPath(f.Name) {
			return f
		}
	}
	return nil
}

// opfPath returns the path of the first rootfile in container.xml, or "".
func opfPath(container []byte) string {
	d := newXMLDecoder(container)
	for {
		token, err := d.Token()
		if err != nil {
			return ""
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "rootfile" {
			return xmlAttr(start, "full-path")
		}
	}
}

// findZipFile prefers a file with the exact name to one in another case.
func findZipFile(files []*zip.File, name string) *zip.File {
	var found *zip.File
	for _, f := range files {
		if f.Name == name {
			return f
		}
		if found == nil && strings.EqualFold(f.Name, name) {
			found = f
		}
	}
	return found
}

// resolveHref finds the file that a link in a document of the folder dir points
// to. It returns nil if there is none, or if the link leaves the archive.
func resolveHref(files []*zip.File, dir, href string) *zip.File {
	href, _, _ = strings.Cut(href, "#")
	if href == "" {
		return nil
	}
	names := []string{href}
	if decoded, err := url.PathUnescape(href); err == nil && decoded != href {
		names = []string{decoded, href} // some programs do not encode links
	}
	for _, name := range names {
		name = path.Join(dir, name)
		if !fs.ValidPath(name) {
			continue
		}
		if f := findZipFile(files, name); f != nil {
			return f
		}
	}
	return nil
}

// xmlAttr returns the attribute name, with any namespace prefix, or "".
func xmlAttr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

// opfElement is a child of the metadata element of an OPF document.
type opfElement struct {
	start xml.StartElement
	text  string
}

func (e opfElement) attr(name string) string { return xmlAttr(e.start, name) }

// opfImage is an image of the manifest.
type opfImage struct {
	id, href, properties string
}

// opfDocument is what Parse needs of an OPF document.
type opfDocument struct {
	elements map[string][]opfElement // by name, in document order
	images   []opfImage
}

// parseOPFDocument reads a document as far as it is well-formed.
func parseOPFDocument(data []byte) *opfDocument {
	doc := &opfDocument{elements: map[string][]opfElement{}}
	d := newXMLDecoder(data)
	for count := 0; count < maxOPFElements; {
		token, err := d.Token()
		if err != nil {
			break
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		added, err := doc.addElement(d, start)
		if err != nil {
			break
		}
		if added {
			count++
		}
	}
	return doc
}

// addElement stores the element if it is of use. added is true only for metadata.
func (doc *opfDocument) addElement(d *xml.Decoder, start xml.StartElement) (added bool, err error) {
	name := strings.ToLower(start.Name.Local)
	switch name {
	case "title", "creator", "publisher", "language", "date", "description", "identifier", "meta":
		start = start.Copy()
		text, err := xmlText(d)
		if err != nil {
			return false, err
		}
		doc.elements[name] = append(doc.elements[name], opfElement{start, text})
		return true, nil
	case "item":
		doc.addItem(start)
	case "collection", "spine", "guide": // a collection has metadata of its own
		return false, d.Skip()
	}
	return false, nil
}

func (doc *opfDocument) addItem(start xml.StartElement) {
	image := opfImage{xmlAttr(start, "id"), xmlAttr(start, "href"), xmlAttr(start, "properties")}
	if len(doc.images) == maxOPFImages || image.href == "" {
		return
	}
	switch strings.ToLower(xmlAttr(start, "media-type")) {
	case "image/jpeg", "image/jpg", "image/png", "image/webp":
		doc.images = append(doc.images, image)
	}
}

func (doc *opfDocument) metadata() *Metadata {
	m := &Metadata{
		Title:       doc.title(),
		Language:    doc.first("language"),
		ISBN:        doc.isbn(),
		Authors:     doc.authors(),
		Publisher:   doc.first("publisher"),
		PublishedAt: doc.published(),
	}
	for _, e := range doc.elements["description"] {
		if m.Description = plainText(e.text); m.Description != "" {
			break
		}
	}
	m.Series, m.SeriesIndex = doc.series()
	return m
}

// first returns the first element name that is not empty.
func (doc *opfDocument) first(name string) string {
	for _, e := range doc.elements[name] {
		if text := cleanLine(e.text); text != "" {
			return text
		}
	}
	return ""
}

// meta returns the value of an EPUB 2 <meta name="..." content="...">.
func (doc *opfDocument) meta(name string) string {
	for _, e := range doc.elements["meta"] {
		if e.attr("name") == name {
			return cleanLine(e.attr("content"))
		}
	}
	return ""
}

// refinement returns what an EPUB 3 <meta refines="#id" property="..."> says about
// the element e.
func (doc *opfDocument) refinement(e opfElement, property string) string {
	id := e.attr("id")
	if id == "" {
		return ""
	}
	for _, meta := range doc.elements["meta"] {
		if meta.attr("property") == property && strings.TrimPrefix(meta.attr("refines"), "#") == id {
			return cleanLine(meta.text)
		}
	}
	return ""
}

func (doc *opfDocument) title() string {
	for _, e := range doc.elements["title"] {
		if title := cleanLine(e.text); title != "" && doc.refinement(e, "title-type") == "main" {
			return title
		}
	}
	return doc.first("title")
}

// authors returns the creators that are authors or have no role. If there are
// none, it returns all of them.
func (doc *opfDocument) authors() []string {
	var authors, all []string
	for _, e := range doc.elements["creator"] {
		role := e.attr("role")
		if role == "" {
			role = doc.refinement(e, "role")
		}
		if role == "" || strings.EqualFold(role, "aut") {
			authors = append(authors, e.text)
		}
		all = append(all, e.text)
	}
	if authors = uniqueNames(authors); authors != nil {
		return authors
	}
	return uniqueNames(all)
}

// published returns the date of publication, else one whose event is not given,
// else one of another event.
func (doc *opfDocument) published() *time.Time {
	var undefined, other *time.Time
	for _, e := range doc.elements["date"] {
		date := parseEPUBDate(e.text)
		if date == nil {
			continue
		}
		switch strings.ToLower(e.attr("event")) {
		case "publication":
			return date
		case "":
			if undefined == nil {
				undefined = date
			}
		case "creation", "modification", "conversion": // of the file
		default:
			if other == nil {
				other = date
			}
		}
	}
	if undefined != nil {
		return undefined
	}
	return other
}

// parseEPUBDate returns the day as written, whatever the time zone, or nil.
func parseEPUBDate(s string) *time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006", "2006-01", time.DateOnly, time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return publicationDate(t.Date())
		}
	}
	return nil
}

// isbn prefers an identifier that is said to be an ISBN to one that looks like it.
func (doc *opfDocument) isbn() string {
	bare := ""
	for _, e := range doc.elements["identifier"] {
		isbn, declared := normalizeISBN(e.text)
		scheme := e.attr("scheme")
		switch {
		case isbn == "":
		case declared || strings.EqualFold(scheme, "isbn"):
			return isbn
		case bare == "" && scheme == "" && validISBN(isbn):
			bare = isbn
		}
	}
	return bare
}

// normalizeISBN removes everything but the digits and the final X. It returns ""
// if s does not have the length of an ISBN. declared tells if s began with "isbn".
func normalizeISBN(s string) (isbn string, declared bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	s, declared = strings.CutPrefix(strings.TrimPrefix(s, "urn:"), "isbn")
	var b strings.Builder
	for _, r := range strings.TrimPrefix(s, ":") {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == 'x' && b.Len() == 9:
			b.WriteByte('X')
		case r == ' ' || r == '-' || r >= '\u2010' && r <= '\u2015': // dashes
		default:
			return "", false
		}
	}
	isbn = b.String()
	if len(isbn) != 10 && (len(isbn) != 13 || isbn[9] == 'X') {
		return "", false
	}
	return isbn, declared
}

// validISBN checks the last digit of a normalized ISBN, and the prefix of the
// long ones.
func validISBN(isbn string) bool {
	if len(isbn) == 13 && !strings.HasPrefix(isbn, "978") && !strings.HasPrefix(isbn, "979") {
		return false
	}
	sum := 0
	for i, c := range []byte(isbn) {
		digit := int(c - '0')
		if c == 'X' {
			digit = 10
		}
		if len(isbn) == 10 {
			sum += digit * (10 - i)
		} else {
			sum += digit * (1 + i%2*2)
		}
	}
	if len(isbn) == 10 {
		return sum%11 == 0 && sum != 0
	}
	return sum%10 == 0
}

// series reads the metadata of calibre, else the EPUB 3 collection of type
// series, else any other collection.
func (doc *opfDocument) series() (name string, index float64) {
	if name := doc.meta("calibre:series"); name != "" {
		return name, seriesNumber(doc.meta("calibre:series_index"))
	}
	for _, e := range doc.elements["meta"] {
		if e.attr("property") != "belongs-to-collection" {
			continue
		}
		isSeries := doc.refinement(e, "collection-type") == "series"
		if collection := cleanLine(e.text); collection != "" && (isSeries || name == "") {
			name, index = collection, seriesNumber(doc.refinement(e, "group-position"))
		}
		if isSeries && name != "" {
			break
		}
	}
	return name, index
}

// readCover returns nil if the book has no cover that can be read. dir is the
// folder of the document.
func (doc *opfDocument) readCover(files []*zip.File, dir string) []byte {
	for _, image := range doc.coverCandidates() {
		f := resolveHref(files, dir, image.href)
		if f == nil {
			continue
		}
		if data, err := readZipCover(f); err == nil {
			return data
		}
	}
	return nil
}

// coverCandidates returns the images that may be the cover, best first.
func (doc *opfDocument) coverCandidates() []opfImage {
	var declared, named, rest []opfImage
	cover := doc.meta("cover")
	for _, image := range doc.images {
		switch {
		case strings.Contains(" "+image.properties+" ", " cover-image "):
			declared = append(declared, image)
		case cover != "" && (image.id == cover || image.href == cover): // it should be the id
			named = append(named, image)
		case len(rest) < maxCoverTries:
			rest = append(rest, image)
		}
	}
	all := append(append(declared, named...), rest...)
	return all[:min(len(all), maxCoverTries)]
}
