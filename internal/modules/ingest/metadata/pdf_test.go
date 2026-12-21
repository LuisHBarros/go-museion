package metadata

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// pdfFixture writes a PDF by hand. Object n is objs[n-1]; object 1 is the catalog.
type pdfFixture struct {
	objs    []string
	trailer string
}

func (f *pdfFixture) add(body string) { f.objs = append(f.objs, body) }

func pdfStream(dict, data string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

// bytes writes the file with a classic xref table.
func (f *pdfFixture) bytes() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, len(f.objs))
	for i, o := range f.objs {
		offsets[i] = b.Len()
		_, _ = fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	_, _ = fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(f.objs)+1)
	for _, off := range offsets {
		_, _ = fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	_, _ = fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R %s >>\nstartxref\n%d\n%%%%EOF\n", len(f.objs)+1, f.trailer, xref)
	return b.Bytes()
}

// compressed writes the file with an xref stream, and with the objects that are
// not streams inside an object stream.
func (f *pdfFixture) compressed() []byte {
	var b, head, body bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	n := len(f.objs)
	objStm, xrefNum := n+1, n+2
	entries := make([][3]int, n+3)
	index := 0
	for i, o := range f.objs {
		if strings.Contains(o, "endstream") {
			entries[i+1] = [3]int{1, b.Len(), 0}
			_, _ = fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
			continue
		}
		entries[i+1] = [3]int{2, objStm, index}
		_, _ = fmt.Fprintf(&head, "%d %d ", i+1, body.Len())
		body.WriteString(o + "\n")
		index++
	}
	entries[objStm] = [3]int{1, b.Len(), 0}
	stm := pdfStream(fmt.Sprintf("/Type /ObjStm /N %d /First %d /Filter /FlateDecode", index, head.Len()),
		pdfDeflate(append(head.Bytes(), body.Bytes()...)))
	_, _ = fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", objStm, stm)

	xref := b.Len()
	entries[xrefNum] = [3]int{1, xref, 0}
	var rows []byte
	for _, e := range entries {
		// PNG "none" rows, so the predictor is used too.
		rows = append(rows, 0, byte(e[0]))
		rows = binary.BigEndian.AppendUint32(rows, uint32(e[1]))
		rows = append(rows, byte(e[2]))
	}
	dict := fmt.Sprintf("/Type /XRef /Size %d /W [1 4 1] /Root 1 0 R %s /Filter /FlateDecode "+
		"/DecodeParms << /Predictor 12 /Columns 6 >>", xrefNum+1, f.trailer)
	_, _ = fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\nstartxref\n%d\n%%%%EOF\n", xrefNum, pdfStream(dict, pdfDeflate(rows)), xref)
	return b.Bytes()
}

func pdfDeflate(data []byte) string {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.String()
}

func pdfJPEG(w, h int) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.String()
}

const pdfXMPHead = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:prism="http://prismstandard.org/namespaces/basic/2.0/"`

const pdfXMPTail = `</rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>`

const pdfFullXMP = pdfXMPHead + `>
<dc:title><rdf:Alt><rdf:li xml:lang="pt">O Hobbit</rdf:li><rdf:li xml:lang="x-default">The Hobbit</rdf:li></rdf:Alt></dc:title>
<dc:creator><rdf:Seq><rdf:li>Tolkien, J.R.R.</rdf:li><rdf:li>Alan Lee</rdf:li></rdf:Seq></dc:creator>
<dc:description><rdf:Alt><rdf:li xml:lang="x-default">There &amp; back again</rdf:li></rdf:Alt></dc:description>
<dc:publisher><rdf:Bag><rdf:li>Allen &amp; Unwin</rdf:li></rdf:Bag></dc:publisher>
<dc:language><rdf:Bag><rdf:li>en-GB</rdf:li></rdf:Bag></dc:language>
<dc:identifier>urn:isbn:978-0-306-40615-7</dc:identifier>
<prism:publicationDate><rdf:Bag><rdf:li>1937-09-21</rdf:li></rdf:Bag></prism:publicationDate>
<dc:date><rdf:Seq><rdf:li>2019-05-01T10:00:00Z</rdf:li></rdf:Seq></dc:date>` + pdfXMPTail

// pdfBook has one page with the content and the resources given.
func pdfBook(info, xmp, content, resources string, extra ...string) *pdfFixture {
	f := &pdfFixture{}
	catalog := "<< /Type /Catalog /Pages 2 0 R"
	if xmp != "" {
		catalog += " /Metadata 6 0 R"
	}
	f.add(catalog + " >>")
	f.add("<< /Type /Pages /Kids [3 0 R] /Count 1 /MediaBox [0 0 600 800] >>")
	f.add("<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << " + resources + " >> >>")
	f.add(pdfStream("", content))
	f.add(info)
	f.add(pdfStream("/Type /Metadata /Subtype /XML", xmp))
	for _, o := range extra { // from object 7 on
		f.add(o)
	}
	if info != "" {
		f.trailer = "/Info 5 0 R"
	} else {
		f.objs[4] = "null"
	}
	return f
}

func parsePDF(t *testing.T, data []byte) *Metadata {
	t.Helper()
	m, err := PDF{}.Parse(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return m
}

func TestPDFMetadata(t *testing.T) {
	info := `<< /Title (Info title) /Author (Ann Lee; Bob Ray) /Subject (About \(it\)) /CreationDate (D:20200102030405Z) >>`
	date := func(y int, m time.Month, d int) *time.Time {
		v := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		return &v
	}
	cut, _, _ := strings.Cut(pdfFullXMP, "<dc:creator>")
	full := Metadata{
		Title: "The Hobbit", Description: "There & back again", Language: "en-GB", ISBN: "9780306406157",
		Authors: []string{"Tolkien, J.R.R.", "Alan Lee"}, Publisher: "Allen & Unwin", PublishedAt: date(1937, 9, 21),
	}
	fromInfo := Metadata{Title: "Info title", Description: "About (it)", Authors: []string{"Ann Lee", "Bob Ray"}}
	tests := []struct {
		name, info, xmp string
		want            Metadata
	}{
		{"nothing", "", "", Metadata{}},
		{"info only, creation date ignored", info, "", fromInfo},
		{"xmp wins", info, pdfFullXMP, full},
		{"xmp only", "", pdfFullXMP, full},
		{"broken xmp falls back to info", info, "<x:xmpmeta><<<", fromInfo},
		{"xmp cut short keeps what was read", "", cut, Metadata{Title: "The Hobbit"}},
		{
			"empty xmp fields fall back to info", info,
			pdfXMPHead + `><dc:title><rdf:Alt><rdf:li xml:lang="x-default"> </rdf:li></rdf:Alt></dc:title>` + pdfXMPTail, fromInfo,
		},
		{
			"junk xmp title falls back to info", info,
			pdfXMPHead + `><dc:title><rdf:Alt><rdf:li>book.indd</rdf:li></rdf:Alt></dc:title>` + pdfXMPTail, fromInfo,
		},
		{
			"xmp attributes", "", pdfXMPHead + ` dc:title="Short" dc:date="1999-05" prism:isbn="0-306-40615-2">` + pdfXMPTail,
			Metadata{Title: "Short", ISBN: "0306406152", PublishedAt: date(1999, 5, 1)},
		},
		{"utf-16 title", "<< /Title <FEFF004F00200048006F006200620069007400E9> >>", "", Metadata{Title: "O Hobbité"}},
		{"pdfdoc title", "<< /Title (Mem\\363ria\\000 \\r\\n viva) >>", "", Metadata{Title: "Memória viva"}},
		{"wrong types", "<< /Title 12 /Author [1 2] /Subject /Name >>", "", Metadata{}},
	}
	for _, tt := range tests {
		f := pdfBook(tt.info, tt.xmp, "", "")
		for layout, data := range map[string][]byte{"classic": f.bytes(), "compressed": f.compressed()} {
			t.Run(tt.name+"/"+layout, func(t *testing.T) {
				checkPDFMetadata(t, parsePDF(t, data), tt.want)
			})
		}
	}
}

func checkPDFMetadata(t *testing.T, got *Metadata, want Metadata) {
	t.Helper()
	if g, w := fmt.Sprintf("%+v", pdfComparable(*got)), fmt.Sprintf("%+v", pdfComparable(want)); g != w {
		t.Errorf("got  %s\nwant %s", g, w)
	}
}

func pdfComparable(m Metadata) any {
	date := ""
	if m.PublishedAt != nil {
		date = m.PublishedAt.Format(time.RFC3339)
	}
	m.PublishedAt = nil
	return struct {
		M    Metadata
		Date string
	}{m, date}
}

func TestPDFTitle(t *testing.T) {
	for in, want := range map[string]string{
		"  The   Hobbit ":             "The Hobbit",
		"untitled":                    "",
		"Untitled-1":                  "",
		"Untitled Document":           "",
		"Document1":                   "",
		"Microsoft Word - x.doc":      "",
		"Microsoft PowerPoint - talk": "",
		"book.pdf":                    "",
		"My final book v2.INDD":       "",
		"C:\\tmp\\book.docx":          "",
		"Untitled Goose Game":         "Untitled Goose Game",
		"Learning Node.js":            "Learning Node.js",
		"Dr. No":                      "Dr. No",
	} {
		if got := pdfTitle(in); got != want {
			t.Errorf("pdfTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPDFAuthors(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"Tolkien, J.R.R.", []string{"Tolkien, J.R.R."}},
		{"García Márquez, G. J.", []string{"García Márquez, G. J."}},
		{"van Rossum, Guido", []string{"van Rossum, Guido"}},
		{"Ann Lee;Bob Ray ; ", []string{"Ann Lee", "Bob Ray"}},
		{"Lee, Ann; Ray, Bob", []string{"Lee, Ann", "Ray, Bob"}},
		{"Ann Lee and Bob Ray", []string{"Ann Lee", "Bob Ray"}},
		{"Ann Lee & Bob Ray", []string{"Ann Lee", "Bob Ray"}},
		{"Ann Lee, Bob Ray", []string{"Ann Lee", "Bob Ray"}},
		{"Ann Lee, Bob Ray, and Cy Poe", []string{"Ann Lee", "Bob Ray", "Cy Poe"}},
		{"Martin Luther King, Jr.", []string{"Martin Luther King, Jr."}},
		{"Alessandra Andrade", []string{"Alessandra Andrade"}},
		{"Ann Lee; Ann Lee", []string{"Ann Lee"}},
	}
	for _, tt := range tests {
		if got := pdfAuthors([]string{tt.in}); !slices.Equal(got, tt.want) {
			t.Errorf("pdfAuthors(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestPDFISBN(t *testing.T) {
	for in, want := range map[string]string{
		"9780306406157":              "9780306406157",
		"urn:isbn:978-0-306-40615-7": "9780306406157",
		"ISBN-13: 978 0 306 40615 7": "9780306406157",
		"isbn 0-8044-2957-x":         "080442957X",
		"9780306406158":              "",
		"1234567890128":              "", // a valid EAN, not a book
		"0306406153":                 "",
		"X306406152":                 "",
		"urn:uuid:12345678-1234-1234-1234-123456789012": "",
		"doi:10.1000/182": "",
		"":                "",
	} {
		if got := pdfISBN(in); got != want {
			t.Errorf("pdfISBN(%q) = %q, want %q", in, got, want)
		}
	}
}

const pdfDCT = "/Type /XObject /Subtype /Image /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode"

func pdfDCTImage(w, h int, dict string) string {
	return pdfStream(fmt.Sprintf("%s /Width %d /Height %d %s", pdfDCT, w, h, dict), pdfJPEG(w, h))
}

func TestPDFCover(t *testing.T) {
	const onlyIm = "/XObject << /Im#30 7 0 R >>"
	photo := pdfDCTImage(300, 400, "")
	tests := []struct {
		name, content, resources string
		extra                    []string
		want                     bool
	}{
		{"covers the page", "q 600 0 0 800 0 0 cm /Im0 Do Q", onlyIm, []string{photo}, true},
		{"scale built in steps", "q 0.5 0 0 0.5 0 0 cm q 1200 0 0 1600 0 0 cm /Im0 Do Q Q", onlyIm, []string{photo}, true},
		{"flipped twice", "q 1 0 0 -1 0 800 cm q 600 0 0 -800 0 800 cm /Im0 Do Q Q", onlyIm, []string{photo}, true},
		{"after text and an inline image", "BT (a \\) Do) Tj <</A [1 2]>> BDC <41> Tj ET % x Do\nBI /W 1 /H 1 ID \x01Do/ EI\nq 600 0 0 800 0 0 cm /Im0 Do Q", onlyIm, []string{photo}, true},
		{"small logo on a text page", "q 100 0 0 120 50 600 cm /Im0 Do Q BT (Hello) Tj ET", onlyIm, []string{photo}, false},
		{"mostly outside the page", "q 600 0 0 800 500 0 cm /Im0 Do Q", onlyIm, []string{photo}, false},
		{"never drawn", "BT (Hello) Tj ET", onlyIm, []string{photo}, false},
		{"upside down", "q -600 0 0 -800 600 800 cm /Im0 Do Q", onlyIm, []string{photo}, false},
		{"too few pixels", "q 600 0 0 800 0 0 cm /Im0 Do Q", onlyIm, []string{pdfDCTImage(30, 40, "")}, false},
		{"stencil mask", "q 600 0 0 800 0 0 cm /Im0 Do Q", onlyIm, []string{pdfDCTImage(300, 400, "/ImageMask true")}, false},
		{"inverted", "q 600 0 0 800 0 0 cm /Im0 Do Q", onlyIm, []string{pdfDCTImage(300, 400, "/Decode [1 0 1 0 1 0]")}, false},
		{"jpx", "q 600 0 0 800 0 0 cm /Im0 Do Q", onlyIm, []string{pdfStream("/Subtype /Image /Width 300 /Height 400 /Filter /JPXDecode", "x")}, false},
		{"not a jpeg", "q 600 0 0 800 0 0 cm /Im0 Do Q", onlyIm, []string{pdfStream(pdfDCT+" /Width 300 /Height 400", "nope")}, false},
		{"inside a form", "/Fm0 Do", "/XObject << /Fm0 8 0 R >>", []string{
			photo,
			pdfStream("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /Matrix [600 0 0 800 0 0] /Resources << "+onlyIm+" >>", "/Im0 Do"),
		}, true},
		{"form that draws itself", "/Fm0 Do", "/XObject << /Fm0 7 0 R >>", []string{
			pdfStream("/Type /XObject /Subtype /Form /Resources << /XObject << /Fm0 7 0 R >> >>", "/Fm0 Do /Fm0 Do"),
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := pdfBook("", "", tt.content, tt.resources, tt.extra...)
			m := parsePDF(t, f.bytes())
			if got := m.Cover != nil; got != tt.want {
				t.Fatalf("has cover = %v, want %v", got, tt.want)
			}
			if tt.want && string(m.Cover) != pdfJPEG(300, 400) {
				t.Error("the JPEG was not passed through")
			}
		})
	}
}

func TestPDFCoverWithSplitContentAndWrongLength(t *testing.T) {
	f := pdfBook("", "", "q 600 0 0 800 0 0", "/XObject << /Im0 7 0 R >>", pdfDCTImage(300, 400, ""), pdfStream("", "cm /Im0 Do Q"))
	f.objs[2] = strings.Replace(f.objs[2], "/Contents 4 0 R", "/Contents [4 0 R 8 0 R]", 1)
	f.objs[3] = strings.Replace(f.objs[3], "/Length", "/Length 9", 1)
	f.objs[7] = strings.Replace(f.objs[7], "/Length", "/Len", 1)
	if parsePDF(t, f.bytes()).Cover == nil {
		t.Error("no cover")
	}
}

// TestPDFHybrid has an object that only the xref stream of a classic table knows.
func TestPDFHybrid(t *testing.T) {
	data := pdfBook("<< /Title (Old) >>", "", "", "").bytes()
	prev := bytes.LastIndex(data, []byte("\nxref")) + 1
	info := len(data)
	data = append(data, "5 0 obj\n<< /Title (Hidden) >>\nendobj\n"...)
	stm := len(data)
	row := binary.BigEndian.AppendUint32([]byte{1}, uint32(info))
	data = fmt.Appendf(data, "8 0 obj\n%s\nendobj\n", pdfStream("/Type /XRef /Size 9 /W [1 4 0] /Index [5 1]", string(row)))
	xref := len(data)
	data = fmt.Appendf(data, "xref\n5 1\n0000000000 65535 f \ntrailer\n<< /Size 9 /Root 1 0 R /Info 5 0 R /XRefStm %d /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", stm, prev, xref)
	if got := parsePDF(t, data).Title; got != "Hidden" {
		t.Errorf("title = %q, want Hidden", got)
	}
}

func TestPDFCoverPrefersTheLargestUnmaskedImage(t *testing.T) {
	f := pdfBook("", "", "q 600 0 0 800 0 0 cm /A Do /B Do /C Do Q", "/XObject << /A 7 0 R /B 8 0 R /C 9 0 R >>",
		pdfDCTImage(210, 280, ""), pdfDCTImage(300, 400, ""), pdfDCTImage(600, 800, "/SMask 7 0 R"))
	if got := parsePDF(t, f.bytes()).Cover; string(got) != pdfJPEG(300, 400) {
		t.Errorf("wrong image, %d bytes", len(got))
	}
}

func TestPDFCoverOnRotatedPage(t *testing.T) {
	for content, want := range map[string]bool{
		"q 600 0 0 800 0 0 cm /Im0 Do Q":    false, // shown sideways
		"q 0 800 -600 0 600 0 cm /Im0 Do Q": true,  // turned back by the page
	} {
		f := pdfBook("", "", content, "/XObject << /Im0 7 0 R >>", pdfDCTImage(400, 300, ""))
		f.objs[1] = strings.Replace(f.objs[1], "/Count 1", "/Count 1 /Rotate 90", 1)
		if got := parsePDF(t, f.bytes()).Cover != nil; got != want {
			t.Errorf("%s: has cover = %v, want %v", content, got, want)
		}
	}
}

// TestPDFCoverFromPixels checks images that are stored as plain pixels, and
// therefore have to be encoded.
func TestPDFCoverFromPixels(t *testing.T) {
	const w, h = 400, 400
	red := color.RGBA{R: 255, A: 255}
	rgb := bytes.Repeat([]byte{255, 0, 0}, w*h)
	var sub, up []byte
	for y := range h {
		sub = append(append(sub, 1, 255, 0, 0), make([]byte, 3*(w-1))...)
		if y == 0 {
			up = append(append(up, 0), rgb[:3*w]...)
		} else {
			up = append(append(up, 2), make([]byte, 3*w)...)
		}
	}
	black, white := color.RGBA{A: 255}, color.RGBA{R: 255, G: 255, B: 255, A: 255}
	flate := func(dict string, data []byte) string {
		return pdfStream("/Subtype /Image /Width 400 /Height 400 /Filter /FlateDecode "+dict, pdfDeflate(data))
	}
	const parms = " /DecodeParms << /Predictor 15 /Colors 3 /Columns 400 >>"
	tests := []struct {
		name, image string
		want        *color.RGBA
	}{
		{"rgb", flate("/BitsPerComponent 8 /ColorSpace /DeviceRGB", rgb), &red},
		{"rgb with the sub filter", flate("/BitsPerComponent 8 /ColorSpace [/ICCBased 8 0 R]"+parms, sub), &red},
		{"rgb with the up filter", flate("/BitsPerComponent 8 /ColorSpace /DeviceRGB"+parms, up), &red},
		{"rgb with the tiff predictor", flate("/BitsPerComponent 8 /ColorSpace /DeviceRGB"+strings.Replace(parms, "15", "2", 1),
			bytes.Repeat(append([]byte{255, 0, 0}, make([]byte, 3*(w-1))...), h)), &red},
		{"indexed", flate("/BitsPerComponent 4 /ColorSpace [/Indexed /DeviceRGB 1 <0000FFFF0000>]", bytes.Repeat([]byte{0x11}, w*h/2)), &red},
		{"gray", flate("/BitsPerComponent 8 /ColorSpace /DeviceGray", make([]byte, w*h)), &black},
		{"one bit, inverted", flate("/BitsPerComponent 1 /ColorSpace /DeviceGray /Decode [1 0]", bytes.Repeat([]byte{255}, w*h/8)), &black},
		{"no filter", pdfStream("/Subtype /Image /Width 400 /Height 400 /BitsPerComponent 8 /ColorSpace /DeviceRGB", string(rgb)), &red},
		{"run length", pdfStream("/Subtype /Image /Width 400 /Height 400 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /RunLengthDecode",
			strings.Repeat("\x81\x00", w*h/128)+"\x80"), &black},
		// Each 1 bit of a group 4 fax means a row like the one above, and the first is white.
		{"fax", pdfStream("/Subtype /Image /Width 400 /Height 400 /BitsPerComponent 1 /ColorSpace /DeviceGray /Filter /CCITTFaxDecode "+
			"/DecodeParms << /K -1 /Columns 400 >>", strings.Repeat("\xff", h/8)+"\x00\x10\x01"), &white},
		{"cmyk", flate("/BitsPerComponent 8 /ColorSpace /DeviceCMYK", make([]byte, 4*w*h)), nil},
		{"too short", flate("/BitsPerComponent 8 /ColorSpace /DeviceRGB", rgb[:1000]), nil},
		{"too many pixels", pdfStream("/Subtype /Image /Width 8000 /Height 8000 /BitsPerComponent 8 /ColorSpace /DeviceGray /Filter /FlateDecode", "x"), nil},
		{"index out of range", flate("/BitsPerComponent 8 /ColorSpace [/Indexed /DeviceRGB 0 <00>]", make([]byte, w*h)), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := pdfBook("", "", "q 600 0 0 800 0 0 cm /Im0 Do Q", "/XObject << /Im0 7 0 R >>", tt.image, pdfStream("/N 3", "icc"))
			checkPDFCoverColor(t, parsePDF(t, f.bytes()).Cover, tt.want)
		})
	}
}

// TestPDFPNGFilters undoes the filters that image/png chose for a photo-like image.
func TestPDFPNGFilters(t *testing.T) {
	const size = 256
	src := image.NewRGBA(image.Rect(0, 0, size, size))
	for i := range size * size {
		x, y := i%size, i/size
		src.SetRGBA(x, y, color.RGBA{R: byte(x * y / 255), G: byte(x ^ y), B: byte(x*x/300 + y), A: 255})
	}
	var file bytes.Buffer
	if err := png.Encode(&file, src); err != nil {
		t.Fatal(err)
	}
	var idat []byte
	for b := file.Bytes()[8:]; len(b) > 0; {
		n := binary.BigEndian.Uint32(b)
		if string(b[4:8]) == "IDAT" {
			idat = append(idat, b[8:8+n]...)
		}
		b = b[12+n:]
	}
	zr, err := zlib.NewReader(bytes.NewReader(idat))
	if err != nil {
		t.Fatal(err)
	}
	r := &pdfPNGReader{r: zr, step: 3, row: make([]byte, 3*size), last: make([]byte, 3*size)}
	row := make([]byte, 3*size)
	for y := range size {
		if _, err := io.ReadFull(r, row); err != nil {
			t.Fatal(err)
		}
		for x := range size {
			want := src.RGBAAt(x, y)
			if got := (color.RGBA{R: row[3*x], G: row[3*x+1], B: row[3*x+2], A: 255}); got != want {
				t.Fatalf("pixel %d,%d = %v, want %v", x, y, got, want)
			}
		}
	}
}

func checkPDFCoverColor(t *testing.T, cover []byte, want *color.RGBA) {
	t.Helper()
	if want == nil {
		if cover != nil {
			t.Error("got a cover, want none")
		}
		return
	}
	img, _, err := image.Decode(bytes.NewReader(cover))
	if err != nil {
		t.Fatalf("decode cover: %v", err)
	}
	r, g, b, _ := img.At(200, 200).RGBA()
	near := func(got uint32, want uint8) bool { return max(int(got>>8), int(want))-min(int(got>>8), int(want)) < 6 }
	if !near(r, want.R) || !near(g, want.G) || !near(b, want.B) {
		t.Errorf("colour = %d %d %d, want %v", r>>8, g>>8, b>>8, *want)
	}
}

func TestPDFDamaged(t *testing.T) {
	good := pdfBook("<< /Title (Saved) >>", "", "", "").bytes()
	startxref := bytes.LastIndex(good, []byte("startxref"))
	tests := []struct {
		name  string
		data  []byte
		title string
		fails bool
	}{
		{"empty", nil, "", true},
		{"garbage", bytes.Repeat([]byte("garbage "), 1000), "", true},
		{"header only", []byte("%PDF-1.4\n"), "", true},
		{"junk before the header", append([]byte("junk\n"), good...), "Saved", false},
		{"wrong startxref", append(bytes.Clone(good[:startxref]), "startxref\n7\n%%EOF"...), "Saved", false},
		{"wrong offsets", bytes.Replace(good, []byte("0000000015"), []byte("0000000003"), 1), "Saved", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := PDF{}.Parse(context.Background(), bytes.NewReader(tt.data), int64(len(tt.data)))
			if (err != nil) != tt.fails {
				t.Fatalf("error = %v, want an error: %v", err, tt.fails)
			}
			if err == nil && m.Title != tt.title {
				t.Errorf("title = %q, want %q", m.Title, tt.title)
			}
		})
	}
	for _, data := range [][]byte{good, pdfBook("<< /Title (x) >>", pdfFullXMP, "", "").compressed()} {
		for n := range len(data) { // cut anywhere: no panic
			_, _ = PDF{}.Parse(context.Background(), bytes.NewReader(data[:n]), int64(n))
		}
	}
}

func TestPDFIncrementalUpdate(t *testing.T) {
	data := pdfBook("<< /Title (Old) >>", "", "", "").bytes()
	prev := bytes.LastIndex(data, []byte("\nxref")) + 1
	off := len(data)
	data = append(data, "5 0 obj\n<< /Title (New) >>\nendobj\n"...)
	xref := len(data)
	data = fmt.Appendf(data, "xref\n5 1\n%010d 00000 n \ntrailer\n<< /Size 7 /Root 1 0 R /Info 5 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", off, prev, xref)
	if got := parsePDF(t, data).Title; got != "New" {
		t.Errorf("title = %q, want New", got)
	}
}

// TestPDFLoops checks files whose references go in circles.
func TestPDFLoops(t *testing.T) {
	f := pdfBook("5 0 R", "", "", "")
	f.objs[1] = "<< /Type /Pages /Kids [2 0 R 2 0 R] /Parent 2 0 R /Count 1 >>"
	parsePDF(t, f.bytes())

	f = pdfBook("<< /Title (Loop) >>", "", "", "")
	self := bytes.LastIndex(f.bytes(), []byte("\nxref")) + 1
	f.trailer += fmt.Sprintf(" /Prev %d", self)
	if got := parsePDF(t, f.bytes()).Title; got != "Loop" {
		t.Errorf("title = %q, want Loop", got)
	}

	f = pdfBook("<< /Title (Len) >>", "", "", "")
	f.objs[3] = "<< /Length 4 0 R >>\nstream\nx\nendstream"
	if got := parsePDF(t, f.bytes()).Title; got != "Len" {
		t.Errorf("title = %q, want Len", got)
	}
}

func TestPDFEncrypted(t *testing.T) {
	plain := pdfBook("<< /Title (Secret) >>", "", "", "").bytes()
	for _, tt := range []struct{ user, title string }{{"", "Secret"}, {"pw", ""}} {
		conf := model.NewStatelessConfiguration()
		conf.OwnerPW, conf.UserPW = "owner", tt.user
		var b bytes.Buffer
		if err := api.Encrypt(context.Background(), bytes.NewReader(plain), &b, conf); err != nil {
			t.Fatalf("encrypt: %v", err)
		}
		if got := parsePDF(t, b.Bytes()).Title; got != tt.title {
			t.Errorf("user password %q: title = %q, want %q", tt.user, got, tt.title)
		}
	}
}

func TestPDFCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data := pdfBook("", "", "", "").bytes()
	if _, err := (PDF{}).Parse(ctx, bytes.NewReader(data), int64(len(data))); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

type pdfFailingReader struct {
	io.ReaderAt
	after int64
}

var errPDFDisk = errors.New("disk error")

func (r pdfFailingReader) ReadAt(p []byte, off int64) (int, error) {
	if off < r.after {
		return 0, errPDFDisk
	}
	return r.ReaderAt.ReadAt(p, off)
}

func TestPDFReadError(t *testing.T) {
	data := pdfBook("<< /Title (x) >>", "", "", "").bytes()
	for _, after := range []int64{1 << 30, 100} {
		r := pdfFailingReader{bytes.NewReader(data), after}
		if _, err := (PDF{}).Parse(context.Background(), r, int64(len(data))); !errors.Is(err, errPDFDisk) {
			t.Errorf("error = %v, want the read error", err)
		}
	}
}

// TestPDFWritesNothing checks that pdfcpu does not make its configuration folder,
// also when parsing concurrently and when repairing a file.
func TestPDFWritesNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("TMPDIR", dir)
	good := pdfBook("<< /Title (x) >>", pdfFullXMP, "", "").bytes()
	broken := bytes.Replace(good, []byte("startxref"), []byte("startxxxx"), 1)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			data := good
			if i%2 == 0 {
				data = broken
			}
			m, err := PDF{}.Parse(context.Background(), bytes.NewReader(data), int64(len(data)))
			if err != nil || m.Title != "The Hobbit" {
				t.Errorf("Parse = %+v, %v", m, err)
			}
		})
	}
	wg.Wait()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("files were written: %v, %v", entries, err)
	}
}

// pdfHugeFile is a PDF of any size that takes no memory: the gap reads as zeros.
type pdfHugeFile struct {
	head, tail []byte
	gap        int64
}

func (f pdfHugeFile) size() int64 { return int64(len(f.head)) + f.gap + int64(len(f.tail)) }

func (f pdfHugeFile) ReadAt(p []byte, off int64) (int, error) {
	clear(p)
	if off < int64(len(f.head)) {
		copy(p, f.head[off:])
	}
	tailAt := int64(len(f.head)) + f.gap
	for i := max(tailAt-off, 0); i < int64(len(p)); i++ {
		at := off + i - tailAt
		if at >= int64(len(f.tail)) {
			return int(i), io.EOF
		}
		p[i] = f.tail[at]
	}
	return len(p), nil
}

// newPDFHugeFile has an image stream of gap bytes between its first objects and
// the rest.
func newPDFHugeFile(gap int64, startxref bool) pdfHugeFile {
	f := pdfBook("<< /Title (Huge) >>", "", "q 600 0 0 800 0 0 cm /Im0 Do Q", "/XObject << /Im0 7 0 R /Im1 8 0 R >>", pdfDCTImage(300, 400, ""))
	var head, tail bytes.Buffer
	head.WriteString("%PDF-1.4\n")
	var offsets []int64
	for i, o := range f.objs {
		offsets = append(offsets, int64(head.Len()))
		_, _ = fmt.Fprintf(&head, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	offsets = append(offsets, int64(head.Len()))
	_, _ = fmt.Fprintf(&head, "8 0 obj\n<< /Subtype /Image /Width 1 /Height 1 /Length %d >>\nstream\n", gap)
	tail.WriteString("\nendstream\nendobj\n")
	xref := int64(head.Len()) + gap + int64(tail.Len())
	tail.WriteString("xref\n0 9\n0000000000 65535 f \n")
	for _, off := range offsets {
		_, _ = fmt.Fprintf(&tail, "%010d 00000 n \n", off)
	}
	tail.WriteString("trailer\n<< /Size 9 /Root 1 0 R /Info 5 0 R >>\n")
	if startxref {
		_, _ = fmt.Fprintf(&tail, "startxref\n%d\n%%%%EOF\n", xref)
	}
	return pdfHugeFile{head: head.Bytes(), tail: tail.Bytes(), gap: gap}
}

func TestPDFMemory(t *testing.T) {
	const size = 500 << 20
	for _, intact := range []bool{true, false} {
		f := newPDFHugeFile(size, intact)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		m, err := PDF{}.Parse(context.Background(), f, f.size())
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if (m.Title == "Huge" && m.Cover != nil) != intact {
			t.Errorf("intact %v: title %q, %d bytes of cover", intact, m.Title, len(m.Cover))
		}
		// Everything allocated, even if it was freed again.
		if used := after.TotalAlloc - before.TotalAlloc; used > 4<<20 {
			t.Errorf("intact %v: allocated %d MB", intact, used>>20)
		}
	}
}

// TestPDFLargePixelCover checks that a big uncompressed page is scaled down
// while it is read.
func TestPDFLargePixelCover(t *testing.T) {
	const w, h = 2480, 3508 // A4 at 300 dpi, 26 MB of pixels
	f := pdfBook("", "", "q 600 0 0 800 0 0 cm /Im0 Do Q", "/XObject << /Im0 7 0 R >>",
		pdfStream(fmt.Sprintf("/Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /FlateDecode", w, h),
			pdfDeflate(make([]byte, 3*w*h))))
	data := f.bytes()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	m := parsePDF(t, data)
	runtime.ReadMemStats(&after)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(m.Cover))
	if err != nil || cfg.Width < 600 || cfg.Width > 1200 {
		t.Errorf("cover = %+v, %v", cfg, err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 10<<20 {
		t.Errorf("allocated %d MB", used>>20)
	}
}

func FuzzPDF(f *testing.F) {
	const draw = "q 600 0 0 800 0 0 cm /Im0 Do Q"
	book := pdfBook("<< /Title (T) /Author (A and B) >>", pdfFullXMP, draw, "/XObject << /Im0 7 0 R >>", pdfDCTImage(200, 200, ""))
	pixels := pdfBook("", "", draw, "/XObject << /Im0 7 0 R >>",
		pdfStream("/Subtype /Image /Width 200 /Height 200 /BitsPerComponent 8 /ColorSpace /DeviceGray", strings.Repeat("a", 40000)))
	f.Add(book.bytes())
	f.Add(book.compressed())
	f.Add(pixels.bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, cancel := context.WithTimeout(context.Background(), pdfMaxWholeTime+5*time.Second)
		defer cancel()
		m, err := PDF{}.Parse(ctx, bytes.NewReader(data), int64(len(data)))
		if ctx.Err() != nil {
			t.Fatal("too slow")
		}
		if err == nil && len(m.Cover) > maxCoverBytes {
			t.Errorf("cover of %d bytes", len(m.Cover))
		}
	})
}
