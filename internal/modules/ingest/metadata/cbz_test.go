package metadata

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

const testComicInfo = `<?xml version="1.0" encoding="utf-8"?>
<ComicInfo xmlns:xsd="http://www.w3.org/2001/XMLSchema">
  <Title>The Court of Owls</Title><Series>Batman</Series><Number>1</Number>
  <Summary>Gotham &amp; its
  owls.</Summary><Year>2011</Year><Month>11</Month><Day>16</Day>
  <Writer>Scott Snyder, Greg Capullo</Writer><Penciller>greg capullo, Someone</Penciller>
  <Inker>Nobody</Inker><Publisher>DC Comics</Publisher><LanguageISO>en</LanguageISO>
  <Pages><Page Image="0" Type="FrontCover"/></Pages>
</ComicInfo>`

func comicMetadata(cover string) Metadata {
	return Metadata{
		Title:       "The Court of Owls",
		Description: "Gotham & its owls.",
		Language:    "en",
		Authors:     []string{"Scott Snyder", "Greg Capullo", "Someone"},
		Publisher:   "DC Comics",
		Series:      "Batman",
		SeriesIndex: 1,
		PublishedAt: dateOf(2011, time.November, 16),
		Cover:       []byte(cover),
	}
}

func TestCBZ(t *testing.T) {
	data := zipOf(t, entry{"10.jpg", "ten"}, entry{"2.jpg", "two"}, entry{"comicinfo.XML", testComicInfo})
	checkMetadata(t, mustParse(t, CBZ{}, data), comicMetadata("two"))
}

func TestComicInfoFields(t *testing.T) {
	tests := []struct {
		name, xml string
		want      Metadata
	}{
		{"no title", `<Series>S</Series><Number>3</Number>`, Metadata{Series: "S", SeriesIndex: 3}},
		{"decimal", `<Series>S</Series><Number>1.5</Number>`, Metadata{Series: "S", SeriesIndex: 1.5}},
		{"half", `<Series>S</Series><Number>1/2</Number>`, Metadata{Series: "S", SeriesIndex: 0.5}},
		{"divided by zero", `<Series>S</Series><Number>1/0</Number>`, Metadata{Series: "S", SeriesIndex: 1}},
		{"suffix", `<Series>S</Series><Number>12.AU</Number>`, Metadata{Series: "S", SeriesIndex: 12}},
		{"NaN", `<Series>S</Series><Number>NaN</Number>`, Metadata{Series: "S"}},
		{"Inf", `<Series>S</Series><Number>+Inf</Number>`, Metadata{Series: "S"}},
		{"index without series", `<Title>T</Title><Number>4</Number>`, Metadata{Title: "T"}},
		{"year only", `<Year>2001</Year><Month>-1</Month><Day>-1</Day>`, Metadata{PublishedAt: dateOf(2001, 1, 1)}},
		{"no day", `<Year>2001</Year><Month>5</Month>`, Metadata{PublishedAt: dateOf(2001, 5, 1)}},
		{"February 31", `<Year>2001</Year><Month>2</Month><Day>31</Day>`, Metadata{PublishedAt: dateOf(2001, 2, 1)}},
		{"month 13", `<Year>2001</Year><Month>13</Month><Day>5</Day>`, Metadata{PublishedAt: dateOf(2001, 1, 1)}},
		{"unknown year", `<Year>-1</Year><Month>5</Month>`, Metadata{}},
		{"silly year", `<Year>99999</Year>`, Metadata{}},
		{"nothing", ``, Metadata{}},
		{"cut", `<Title>T</Title><Series>S`, Metadata{Title: "T"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			xml := "<ComicInfo>" + tt.xml
			if tt.name != "cut" {
				xml += "</ComicInfo>"
			}
			checkMetadata(t, mustParse(t, CBZ{}, zipOf(t, entry{"ComicInfo.xml", xml})), tt.want)
		})
	}
}

func TestComicInfoPlace(t *testing.T) {
	info := func(title string) string { return "<ComicInfo><Title>" + title + "</Title></ComicInfo>" }
	data := zipOf(t, entry{"__MACOSX/ComicInfo.xml", info("mac")}, entry{"a/b/ComicInfo.xml", info("deep")},
		entry{"a/ComicInfo.xml", info("a")}, entry{"ComicInfo.xml", info("root")})
	if m := mustParse(t, CBZ{}, data); m.Title != "root" {
		t.Errorf("Title = %q, want root", m.Title)
	}
	data = zipOf(t, entry{"a/b/ComicInfo.xml", info("deep")}, entry{`a\ComicInfo.xml`, info("a")})
	if m := mustParse(t, CBZ{}, data); m.Title != "a" {
		t.Errorf("Title = %q, want a", m.Title)
	}
}

func TestComicCover(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		want  string
	}{
		{"natural", []string{"10.jpg", "2.jpg", "1a.txt"}, "2.jpg"},
		{"gif", []string{"1.gif", "2.jpg"}, "1.gif"},
		{"case", []string{"b.JPG", "A.Png"}, "A.Png"},
		{"zeros", []string{"p010.jpg", "p2.jpg", "p0001.webp"}, "p0001.webp"},
		{"folders", []string{"Vol 10/1.jpg", "Vol 2/5.jpg", "Vol 2 extra/1.jpg"}, "Vol 2/5.jpg"},
		{"junk", []string{"__MACOSX/0.jpg", ".hidden.jpg", "a/._1.jpg", "0.bmp", "0.jpg/", "../0.jpg", "5.jpeg"}, "5.jpeg"},
		{"huge numbers", []string{strings.Repeat("9", 40) + ".jpg", strings.Repeat("8", 40) + ".jpg"}, strings.Repeat("8", 40) + ".jpg"},
		{"empty file", []string{"0-empty.jpg", "1.jpg"}, "1.jpg"},
		{"none", []string{"readme.txt"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var entries []entry
			for _, n := range tt.names {
				e := entry{n, n}
				if strings.HasSuffix(n, "/") || strings.Contains(n, "empty") {
					e.body = ""
				}
				entries = append(entries, e)
			}
			if m := mustParse(t, CBZ{}, zipOf(t, entries...)); string(m.Cover) != tt.want {
				t.Errorf("CBZ cover = %q, want %q", m.Cover, tt.want)
			}
			if m := mustParse(t, CBR{}, rar4Of(entries...)); string(m.Cover) != tt.want {
				t.Errorf("CBR cover = %q, want %q", m.Cover, tt.want)
			}
		})
	}
}

func TestCBZBombs(t *testing.T) {
	info := entry{"ComicInfo.xml", "<ComicInfo><Title>T</Title>" + strings.Repeat(" ", 12<<20) + "</ComicInfo>"}
	bombs := map[string][]byte{
		"declared": zipOf(t, entry{"1.jpg", strings.Repeat("a", 12<<20)}, info),
		"lying":    lyingZip(t, "1.jpg", 12<<20, info),
	}
	for name, data := range bombs {
		t.Run(name, func(t *testing.T) {
			checkMemory(t, 12<<20, func() {
				checkMetadata(t, mustParse(t, CBZ{}, data), Metadata{Title: "T"})
			})
		})
	}
}

func TestCBZHugeDirectory(t *testing.T) {
	entries := make([]entry, 9000)
	for i := range entries {
		entries[i].name = fmt.Sprintf("%0250d.txt", i)
	}
	data := zipOf(t, entries...)
	checkMemory(t, 12<<20, func() {
		if _, err := (CBZ{}).Parse(context.Background(), strings.NewReader(string(data)), int64(len(data))); err == nil {
			t.Error("no error")
		}
	})
}

// A ZIP64 header can claim millions of entries, for which archive/zip would
// allocate a slice before it reads any of them.
func TestCBZ64EntryCount(t *testing.T) {
	u64 := func(n uint64) string {
		b := make([]byte, 8)
		for i := range b {
			b[i] = byte(n >> (8 * i))
		}
		return string(b)
	}
	const gap = 1 << 30
	tail := "PK\x06\x06" + u64(44) + strings.Repeat("\x00", 12) + u64(30_000_000) + u64(30_000_000) + u64(0) + u64(gap) +
		"PK\x06\x07\x00\x00\x00\x00" + u64(gap) + "\x01\x00\x00\x00" +
		"PK\x05\x06\x00\x00\x00\x00" + strings.Repeat("\xff", 12) + "\x00\x00"
	g := &gapReader{gap: gap, tail: []byte(tail)}
	checkMemory(t, 2<<20, func() {
		if _, err := (CBZ{}).Parse(context.Background(), g, g.size()); err == nil {
			t.Error("no error")
		}
	})
}

func TestCBZCanceled(t *testing.T) { checkCanceled(t, CBZ{}, zipOf(t, entry{"1.jpg", "1"})) }

func TestCBZTruncated(t *testing.T) {
	checkTruncated(t, CBZ{}, zipOf(t, entry{"1.jpg", "1"}, entry{"ComicInfo.xml", testComicInfo}))
}

func FuzzCBZ(f *testing.F) {
	f.Add(zipOf(f, entry{"1.jpg", "1"}, entry{"ComicInfo.xml", testComicInfo}))
	f.Add(zipOf(f))
	fuzzParser(f, CBZ{})
}

func TestCBZReadError(t *testing.T) {
	checkReadError(t, CBZ{}, zipOf(t, entry{"1.jpg", "1"}, entry{"ComicInfo.xml", testComicInfo}))
}
