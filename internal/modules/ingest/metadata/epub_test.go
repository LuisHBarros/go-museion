package metadata

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

const testContainer = `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`

func opfOf(metadata, manifest string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">` + metadata +
		`</metadata><manifest>` + manifest + `</manifest><spine/></package>`
}

func epubOf(t testing.TB, opf string, more ...entry) []byte {
	t.Helper()
	return zipOf(t, append([]entry{
		{"mimetype", "application/epub+zip"},
		{"META-INF/container.xml", testContainer},
		{"OEBPS/content.opf", opf},
	}, more...)...)
}

func parseOPF(t *testing.T, metadata string) *Metadata {
	t.Helper()
	return mustParse(t, EPUB{}, epubOf(t, opfOf(metadata, "")))
}

const epub2Metadata = `
<dc:title> The   Hobbit </dc:title>
<dc:creator opf:role="aut" opf:file-as="Tolkien, J.R.R.">J.R.R. Tolkien</dc:creator>
<dc:creator opf:role="ill">Alan Lee</dc:creator>
<dc:publisher>HarperCollins</dc:publisher>
<dc:language>en</dc:language>
<dc:date opf:event="modification">2020-05-05</dc:date>
<dc:date opf:event="publication">1937-09-21</dc:date>
<dc:description>&lt;p&gt;In a hole in the &lt;i&gt;gro&lt;/i&gt;und&lt;/p&gt;&lt;p&gt;there lived &amp;amp; ate&lt;br/&gt;a hobbit.&lt;/p&gt;</dc:description>
<dc:identifier opf:scheme="uuid">2d0fe6ac-0b0d-4c3e-8f5c-0f8f4e0a6f11</dc:identifier>
<dc:identifier opf:scheme="ISBN">978-0-261-10221-7</dc:identifier>
<meta name="calibre:series" content="Middle-earth"/>
<meta name="calibre:series_index" content="1.5"/>
<meta name="cover" content="cover-id"/>`

const epub2Manifest = `
<item id="page" href="images/page%201.jpg" media-type="image/jpeg"/>
<item id="cover-id" href="images/my%20cover.png" media-type="image/png"/>`

func TestEPUB2(t *testing.T) {
	data := epubOf(t, opfOf(epub2Metadata, epub2Manifest),
		entry{"OEBPS/images/page 1.jpg", "page"}, entry{"OEBPS/images/my cover.png", "cover"})
	checkMetadata(t, mustParse(t, EPUB{}, data), Metadata{
		Title:       "The Hobbit",
		Description: "In a hole in the ground there lived & ate a hobbit.",
		Language:    "en",
		ISBN:        "9780261102217",
		Authors:     []string{"J.R.R. Tolkien"},
		Publisher:   "HarperCollins",
		Series:      "Middle-earth",
		SeriesIndex: 1.5,
		PublishedAt: dateOf(1937, time.September, 21),
		Cover:       []byte("cover"),
	})
}

func TestEPUB3(t *testing.T) {
	m := parseOPF(t, `
<dc:title id="t1">A Subtitle</dc:title>
<meta refines="#t1" property="title-type">subtitle</meta>
<dc:title id="t2">The Main Title</dc:title>
<meta refines="#t2" property="title-type">main</meta>
<dc:creator id="c1">An Editor</dc:creator>
<meta refines="#c1" property="role" scheme="marc:relators">edt</meta>
<dc:creator id="c2">An Author</dc:creator>
<meta refines="#c2" property="role" scheme="marc:relators">aut</meta>
<dc:creator>Someone Else</dc:creator>
<dc:creator>an author</dc:creator>
<dc:identifier>urn:isbn:0-306-40615-2</dc:identifier>
<dc:date>2011-03</dc:date>
<meta property="belongs-to-collection" id="s0">A Set</meta>
<meta refines="#s0" property="collection-type">set</meta>
<meta refines="#s0" property="group-position">9</meta>
<meta property="belongs-to-collection" id="s1">The Series</meta>
<meta refines="#s1" property="collection-type">series</meta>
<meta refines="#s1" property="group-position">2</meta>`)
	checkMetadata(t, m, Metadata{
		Title:       "The Main Title",
		ISBN:        "0306406152",
		Authors:     []string{"An Author", "Someone Else"},
		Series:      "The Series",
		SeriesIndex: 2,
		PublishedAt: dateOf(2011, time.March, 1),
	})
}

func TestEPUBCreatorsFallback(t *testing.T) {
	m := parseOPF(t, `<dc:creator opf:role="edt">Ed</dc:creator><dc:creator opf:role="trl">Tr</dc:creator>`)
	if want := []string{"Ed", "Tr"}; !reflect.DeepEqual(m.Authors, want) {
		t.Errorf("Authors = %q, want %q", m.Authors, want)
	}
}

func TestEPUBDate(t *testing.T) {
	tests := []struct {
		name, xml string
		want      *time.Time
	}{
		{"year", `<dc:date>1999</dc:date>`, dateOf(1999, 1, 1)},
		{"month", `<dc:date>1999-04</dc:date>`, dateOf(1999, 4, 1)},
		{"day", `<dc:date> 1999-04-05 </dc:date>`, dateOf(1999, 4, 5)},
		{"RFC 3339", `<dc:date>1999-04-05T22:00:00+00:00</dc:date>`, dateOf(1999, 4, 5)},
		{"fraction", `<dc:date>1999-04-05T22:00:00.123Z</dc:date>`, dateOf(1999, 4, 5)},
		{"calibre placeholder", `<dc:date>0101-01-01T00:00:00+00:00</dc:date>`, nil},
		{"zero time", `<dc:date>0001-01-01</dc:date>`, nil},
		{"bad day", `<dc:date>1999-02-31</dc:date>`, nil},
		{"words", `<dc:date>last year</dc:date>`, nil},
		{"broken then good", `<dc:date>soon</dc:date><dc:date>2001</dc:date>`, dateOf(2001, 1, 1)},
		{"no event beats others", `<dc:date opf:event="issued">2000</dc:date><dc:date>2001</dc:date>`, dateOf(2001, 1, 1)},
		{"modification is not publication", `<dc:date opf:event="modification">2001</dc:date>`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { checkDate(t, parseOPF(t, tt.xml).PublishedAt, tt.want) })
	}
}

func TestEPUBISBN(t *testing.T) {
	tests := []struct{ name, xml, want string }{
		{"scheme", `<dc:identifier opf:scheme="isbn">ISBN 978-0-306-40615-7</dc:identifier>`, "9780306406157"},
		{"urn", `<dc:identifier>URN:ISBN:9780306406157</dc:identifier>`, "9780306406157"},
		{"bare 13", `<dc:identifier>978 0306 406157</dc:identifier>`, "9780306406157"},
		{"bare 10 with x", `<dc:identifier>0-8044-2957-x</dc:identifier>`, "080442957X"},
		{"bare bad checksum", `<dc:identifier>9780306406158</dc:identifier>`, ""},
		{"bare timestamp", `<dc:identifier>1234567890128</dc:identifier>`, ""},
		{"zeros", `<dc:identifier>0000000000</dc:identifier>`, ""},
		{"other scheme", `<dc:identifier opf:scheme="GOODREADS">0306406152</dc:identifier>`, ""},
		{"not an ISBN", `<dc:identifier opf:scheme="ISBN">none</dc:identifier>`, ""},
		{"declared beats bare", `<dc:identifier>0306406152</dc:identifier><dc:identifier opf:scheme="ISBN">9780261102217</dc:identifier>`, "9780261102217"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseOPF(t, tt.xml).ISBN; got != tt.want {
				t.Errorf("ISBN = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEPUBDescription(t *testing.T) {
	tests := []struct{ name, xml, want string }{
		{"plain", "a\n  b", "a b"},
		{"cdata", `<![CDATA[<div>a</div><div>b &eacute;&nbsp;c</div>]]>`, "a b é c"},
		{"unescaped markup", `<p>one <b>two</b></p><p>three</p>`, "one two three"},
		{"less than", `1 &lt; 2 and 3 &gt; 2`, "1 < 2 and 3 > 2"},
		{"style and comment", `&lt;style&gt;p{color:red}&lt;/style&gt;a&lt;!-- no &gt; --&gt;b`, "a b"},
		{"HTML entity", `caf&eacute;`, "café"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseOPF(t, "<dc:description>"+tt.xml+"</dc:description>").Description; got != tt.want {
				t.Errorf("Description = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEPUBSeriesIndex(t *testing.T) {
	for in, want := range map[string]float64{"3": 3, "3.25": 3.25, "NaN": 0, "Inf": 0, "-1": 0, "x": 0, strings.Repeat("9", 400): 0} {
		m := parseOPF(t, `<meta name="calibre:series" content="S"/><meta name="calibre:series_index" content="`+in+`"/>`)
		if m.Series != "S" || m.SeriesIndex != want {
			t.Errorf("%.20s: series %q index %v, want %v", in, m.Series, m.SeriesIndex, want)
		}
	}
}

func TestEPUBCover(t *testing.T) {
	const (
		first  = `<item id="a" href="a.jpg" media-type="image/jpeg"/>`
		second = `<item id="b" href="img/b.jpg" media-type="image/jpeg"/>`
	)
	files := []entry{{"OEBPS/a.jpg", "A"}, {"OEBPS/img/b.jpg", "B"}, {"top.jpg", "TOP"}, {"OEBPS/c.svg", "<svg/>"}, {"../evil.jpg", "EVIL"}}
	tests := []struct{ name, metadata, manifest, want string }{
		{"property", `<meta name="cover" content="a"/>`, first + `<item id="b" href="img/b.jpg" media-type="image/jpeg" properties="x cover-image"/>`, "B"},
		{"meta", `<meta name="cover" content="b"/>`, first + second, "B"},
		{"meta with attributes reversed", `<meta content="b" name="cover"/>`, first + second, "B"},
		{"meta with an href", `<meta name="cover" content="img/b.jpg"/>`, first + second, "B"},
		{"first image", "", `<item id="x" href="x.xhtml" media-type="application/xhtml+xml"/>` + first + second, "A"},
		{"parent folder", "", `<item id="t" href="../top.jpg" media-type="image/jpeg"/>`, "TOP"},
		{"svg is skipped", "", `<item id="c" href="c.svg" media-type="image/svg+xml" properties="cover-image"/>` + first, "A"},
		{"outside the archive", "", `<item id="e" href="../../evil.jpg" media-type="image/jpeg"/>`, ""},
		{"encoded outside path", "", `<item id="e" href="..%2F..%2Fevil.jpg" media-type="image/jpeg"/>`, ""},
		{"remote", "", `<item id="r" href="http://example.com/a.jpg" media-type="image/jpeg"/>`, ""},
		{"bad escape", "", `<item id="r" href="%zz.jpg" media-type="image/jpeg"/>`, ""},
		{"missing falls back", `<meta name="cover" content="m"/>`, `<item id="m" href="missing.jpg" media-type="image/jpeg"/>` + first, "A"},
		{"other case", "", `<item id="a" href="A.JPG" media-type="image/jpeg"/>`, "A"},
		{"none", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mustParse(t, EPUB{}, epubOf(t, opfOf(tt.metadata, tt.manifest), files...))
			if string(m.Cover) != tt.want {
				t.Errorf("Cover = %q, want %q", m.Cover, tt.want)
			}
			if tt.want == "" && m.Cover != nil {
				t.Error("Cover is empty but not nil")
			}
		})
	}
}

func TestEPUBOddPrefixes(t *testing.T) {
	opf := `<o:package xmlns:o="http://www.idpf.org/2007/opf" xmlns:zz="http://purl.org/dc/elements/1.1/">
<o:metadata><zz:title>Odd</zz:title><zz:creator o:role="aut">Me</zz:creator>
<o:meta name="cover" content="c"/></o:metadata>
<o:manifest><o:item id="c" href="c.jpg" media-type="image/jpeg"/></o:manifest>
<o:collection role="preview"><o:metadata><zz:title>Not this</zz:title></o:metadata></o:collection></o:package>`
	m := mustParse(t, EPUB{}, epubOf(t, opf, entry{"OEBPS/c.jpg", "C"}))
	checkMetadata(t, m, Metadata{Title: "Odd", Authors: []string{"Me"}, Cover: []byte("C")})
}

func TestEPUBEncodings(t *testing.T) {
	doc := func(encoding string) string {
		return `<?xml version="1.0" encoding="` + encoding + `"?><package><metadata><dc:title>Ação “x”</dc:title><dc:language>pt</dc:language></metadata></package>`
	}
	encode := func(s string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	win := charmap.Windows1252.NewEncoder()
	utf16 := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder()
	tests := []struct{ name, opf, title string }{
		{"UTF-8 with BOM", "\ufeff" + doc("UTF-8"), "Ação “x”"},
		{"windows-1252", encode(win.String(doc("windows-1252"))), "Ação “x”"},
		{"ISO-8859-1", encode(win.String(doc("ISO-8859-1"))), "Ação “x”"},
		{"wrongly declared UTF-8", encode(win.String(doc("utf-8"))), "Ação “x”"},
		{"UTF-16", encode(utf16.String(doc("UTF-16"))), "Ação “x”"},
		{"unknown but UTF-8", doc("klingon"), "Ação “x”"},
		{"unknown", encode(win.String(doc("klingon"))), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := mustParse(t, EPUB{}, epubOf(t, tt.opf))
			if m.Title != tt.title || m.Language != "pt" {
				t.Errorf("title %q language %q, want %q and pt", m.Title, m.Language, tt.title)
			}
		})
	}
}

func TestEPUBBroken(t *testing.T) {
	titled := opfOf(`<dc:title>T</dc:title>`, "")
	tests := []struct {
		name    string
		entries []entry
		title   string
	}{
		{"empty zip", nil, ""},
		{"no OPF", []entry{{"META-INF/container.xml", testContainer}}, ""},
		{"container outside the archive", []entry{{"META-INF/container.xml", strings.Replace(testContainer, "OEBPS/", "../../", 1)}, {"../../content.opf", titled}}, ""},
		{"no container", []entry{{"book/x.opf", titled}}, "T"},
		{"container is not XML", []entry{{"META-INF/container.xml", "\x00\x01<<<"}, {"x.OPF", titled}}, "T"},
		{"OPF is cut", []entry{{"META-INF/container.xml", testContainer}, {"OEBPS/content.opf", opfOf(`<dc:title>T</dc:title><dc:creator>A`, "")[:270]}}, "T"},
		{"OPF is empty", []entry{{"META-INF/container.xml", testContainer}, {"OEBPS/content.opf", ""}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if m := mustParse(t, EPUB{}, zipOf(t, tt.entries...)); m.Title != tt.title {
				t.Errorf("Title = %q, want %q", m.Title, tt.title)
			}
		})
	}
}

func TestEPUBNotAZip(t *testing.T) {
	if _, err := (EPUB{}).Parse(context.Background(), strings.NewReader("not a zip"), 9); err == nil {
		t.Error("no error")
	}
}

func TestEPUBHugeXML(t *testing.T) {
	opf := opfOf(`<dc:title>T</dc:title>`+strings.Repeat(" ", 12<<20)+`<dc:language>en</dc:language>`, "")
	data := epubOf(t, opf)
	checkMemory(t, 8<<20, func() {
		checkMetadata(t, mustParse(t, EPUB{}, data), Metadata{Title: "T"})
	})
}

func TestEPUBManyElements(t *testing.T) {
	data := epubOf(t, opfOf(`<dc:title>T</dc:title>`+strings.Repeat("<dc:creator>a</dc:creator>", 35000), ""))
	checkMemory(t, 24<<20, func() {
		if m := mustParse(t, EPUB{}, data); m.Title != "T" {
			t.Errorf("Title = %q", m.Title)
		}
	})
}

func TestEPUBCoverBomb(t *testing.T) {
	const manifest = `<item id="a" href="bomb.jpg" media-type="image/jpeg"/>`
	opf := opfOf(`<dc:title>T</dc:title>`, manifest)
	bombs := map[string][]byte{
		"declared": epubOf(t, opf, entry{"OEBPS/bomb.jpg", strings.Repeat("a", 12<<20)}),
		"lying": lyingZip(t, "OEBPS/bomb.jpg", 12<<20,
			entry{"META-INF/container.xml", testContainer}, entry{"OEBPS/content.opf", opf}),
	}
	for name, data := range bombs {
		t.Run(name, func(t *testing.T) {
			checkMemory(t, 4<<20, func() {
				checkMetadata(t, mustParse(t, EPUB{}, data), Metadata{Title: "T"})
			})
		})
	}
}

func TestEPUBLargeFile(t *testing.T) {
	// A ZIP may follow other data, so this is a valid 500 MB file.
	g := &gapReader{gap: 500 << 20, tail: epubOf(t, opfOf(`<dc:title>T</dc:title>`, ""))}
	checkMemory(t, 2<<20, func() {
		m, err := EPUB{}.Parse(context.Background(), g, g.size())
		if err != nil || m.Title != "T" {
			t.Errorf("Parse = %+v, %v", m, err)
		}
	})
}

func TestEPUBCanceled(t *testing.T) { checkCanceled(t, EPUB{}, epubOf(t, opfOf("", ""))) }

func TestEPUBTruncated(t *testing.T) {
	checkTruncated(t, EPUB{}, epubOf(t, opfOf(epub2Metadata, epub2Manifest), entry{"OEBPS/images/page 1.jpg", "page"}))
}

func TestEPUBConcurrentUse(t *testing.T) {
	data := epubOf(t, opfOf(epub2Metadata, epub2Manifest))
	for i := range 4 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			if _, err := (EPUB{}).Parse(context.Background(), bytes.NewReader(data), int64(len(data))); err != nil {
				t.Error(err)
			}
		})
	}
}

func FuzzEPUB(f *testing.F) {
	f.Add(epubOf(f, opfOf(epub2Metadata, epub2Manifest), entry{"OEBPS/images/my cover.png", "cover"}))
	f.Add(zipOf(f))
	fuzzParser(f, EPUB{})
}

func TestEPUBReadError(t *testing.T) {
	checkReadError(t, EPUB{}, epubOf(t, opfOf(epub2Metadata, epub2Manifest), entry{"OEBPS/images/my cover.png", "cover"}))
}
