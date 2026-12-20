package ingest

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestParseFilename(t *testing.T) {
	tests := []struct {
		name   string
		title  string
		series string
		index  float64
		year   int // 0 means none
	}{
		// Volumes, chapters and issues.
		{"Series Name v03 (2021).cbz", "Series Name v03", "Series Name", 3, 2021},
		{"Series Name #12.cbr", "Series Name #12", "Series Name", 12, 0},
		{"Series Name 012 (2019) (Digital) (Group).cbz", "Series Name 012", "Series Name", 12, 2019},
		{"Series Name Vol. 3.cbz", "Series Name Vol. 3", "Series Name", 3, 0},
		{"Series Name vol.3.cbz", "Series Name vol.3", "Series Name", 3, 0},
		{"Series Name, Volume 3.epub", "Series Name, Volume 3", "Series Name", 3, 0},
		{"Series Name - Vol 10 - The End.cbz", "Series Name - Vol 10 - The End", "Series Name", 10, 0},
		{"Series Name ch 7.cbz", "Series Name ch 7", "Series Name", 7, 0},
		{"Series Name Chapter 7.5.cbz", "Series Name Chapter 7.5", "Series Name", 7.5, 0},
		{"Series Name c012.cbz", "Series Name c012", "Series Name", 12, 0},
		{"Series Name c1054.cbz", "Series Name c1054", "Series Name", 1054, 0},
		{"Series Name v1.5.cbz", "Series Name v1.5", "Series Name", 1.5, 0},
		{"Series Name V02 The Court.cbz", "Series Name V02 The Court", "Series Name", 2, 0},
		{"Series Name v01-03.cbz", "Series Name v01-03", "Series Name", 1, 0},
		{"Series Name (Vol. 3).cbz", "Series Name Vol. 3", "Series Name", 3, 0},
		{"Vol. 3.cbz", "Vol. 3", "", 3, 0},
		{"#0.cbz", "#0", "", 0, 0},

		// The index is the narrowest one; the series is what comes first.
		{"Series Name v03 c012.cbz", "Series Name v03 c012", "Series Name", 12, 0},
		{"Series Name v2 #12.cbz", "Series Name v2 #12", "Series Name", 12, 0},
		{"Series 2 v03.cbz", "Series 2 v03", "Series 2", 3, 0},

		// Bare numbers.
		{"Series Name 12.cbz", "Series Name 12", "Series Name", 12, 0},
		{"Series Name 12.zip", "Series Name 12", "Series Name", 12, 0},
		{"Series Name 012 - The Court.cbz", "Series Name 012 - The Court", "Series Name", 12, 0},
		{"Series Name - 012.cbz", "Series Name - 012", "Series Name", 12, 0},
		{"Series Name 01 of 06.cbz", "Series Name 01 of 06", "Series Name", 1, 0},
		{"Series Name 1054.cbz", "Series Name 1054", "Series Name", 1054, 0},
		{"Blade Runner 2049.cbz", "Blade Runner 2049", "", 0, 0},
		{"Blade Runner 2049 - 01.cbz", "Blade Runner 2049 - 01", "Blade Runner 2049", 1, 0},
		{"Batman v2016 012 (2017).cbz", "Batman v2016 012", "Batman v2016", 12, 2017},
		{"100 Bullets.cbz", "100 Bullets", "", 0, 0},
		{"Area 51 Secrets.cbz", "Area 51 Secrets", "", 0, 0},
		{"Series Name 01.epub", "Series Name 01", "Series Name", 1, 0},
		{"Fahrenheit 451.epub", "Fahrenheit 451", "", 0, 0},
		{"Catch 22 - A Novel.epub", "Catch 22 - A Novel", "", 0, 0},
		{"1984.epub", "1984", "", 0, 0},
		{"1984.cbz", "1984", "", 0, 0},
		{"007.epub", "007", "", 0, 0},
		{"0.epub", "0", "", 0, 0},

		// Words that only look like markers.
		{"The V8 Engine.epub", "The V8 Engine", "", 0, 0},
		{"The C11 Standard.pdf", "The C11 Standard", "", 0, 0},
		{"Vitamin C12.epub", "Vitamin C12", "", 0, 0},
		{"Henry V 2.epub", "Henry V 2", "", 0, 0},
		{"C# 12 in a Nutshell.pdf", "C# 12 in a Nutshell", "", 0, 0},
		{"Vol de Nuit.epub", "Vol de Nuit", "", 0, 0},
		{"V.epub", "V", "", 0, 0},

		// Years and groups.
		{"Dune (1965).epub", "Dune", "", 0, 1965},
		{"Dune [1965].epub", "Dune", "", 0, 1965},
		{"Dune (1965-1969).epub", "Dune", "", 0, 1965},
		{"Dune (Retail) (1965) (2005).epub", "Dune", "", 0, 1965},
		{"Dune (9999).epub", "Dune", "", 0, 0},
		{"[Group] Dune {x} (a (nested) b).epub", "Dune", "", 0, 0},
		{"(2021).cbz", "(2021)", "", 0, 2021},
		{"[Group].cbz", "[Group]", "", 0, 0},
		{"Dune (unclosed.epub", "Dune (unclosed", "", 0, 0},

		// Plain titles.
		{"Dune.epub", "Dune", "", 0, 0},
		{"DUNE.EPUB", "DUNE", "", 0, 0},
		{"Dune", "Dune", "", 0, 0},
		{"Mr. Robot", "Mr. Robot", "", 0, 0},
		{"Go 1.5.epub", "Go 1.5", "", 0, 0},
		{"Frank Herbert - Dune.epub", "Frank Herbert - Dune", "", 0, 0},
		{"The_Left_Hand__of_Darkness.epub", "The Left Hand of Darkness", "", 0, 0},
		{"Series_Name_v03_(2021).cbz", "Series Name v03", "Series Name", 3, 2021},
		{"  Dune  .epub", "Dune", "", 0, 0},
		{"Memórias Póstumas de Brás Cubas.epub", "Memórias Póstumas de Brás Cubas", "", 0, 0},
		{"ワンピース v03 (2021).cbz", "ワンピース v03", "ワンピース", 3, 2021},
		{"dir/sub/Dune.epub", "Dune", "", 0, 0},
		{`C:\books\Dune.epub`, "Dune", "", 0, 0},
		{"Du\x00ne\n.epub", "Du ne", "", 0, 0},
		{"Dune\xff.epub", "Dune", "", 0, 0},

		// Hardly any name.
		{"", "", "", 0, 0},
		{".epub", "", "", 0, 0},
		{"  .cbz", "", "", 0, 0},
		{"___.epub", "___", "", 0, 0},
		{"-.epub", "-", "", 0, 0},
		{"().epub", "()", "", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := parseFilename(tt.name)
			if m.Title != tt.title {
				t.Errorf("Title = %q, want %q", m.Title, tt.title)
			}
			if m.Series != tt.series || m.SeriesIndex != tt.index {
				t.Errorf("Series = %q %v, want %q %v", m.Series, m.SeriesIndex, tt.series, tt.index)
			}
			checkFilenameYear(t, m.PublishedAt, tt.year)
			if m.Authors != nil {
				t.Errorf("Authors = %q, want none", m.Authors)
			}
		})
	}
}

// checkFilenameYear fails unless got is January 1 of year, or nil if year is 0.
func checkFilenameYear(t *testing.T, got *time.Time, year int) {
	t.Helper()
	if year == 0 {
		if got != nil {
			t.Errorf("PublishedAt = %v, want none", got)
		}
		return
	}
	want := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
	if got == nil || !got.Equal(want) {
		t.Errorf("PublishedAt = %v, want %v", got, want)
	}
}

// A hostile name must not take long, as it would if each level of the nesting
// below were unwrapped. The limit is generous because CI is slow under -race.
func TestParseFilenameLongName(t *testing.T) {
	const n = 20_000
	start := time.Now()
	m := parseFilename(strings.Repeat("(", n) + "x" + strings.Repeat(")", n) + ".cbz")
	if m.Title == "" {
		t.Error("Title is empty")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

func FuzzParseFilename(f *testing.F) {
	for _, s := range []string{"Series v03 (2021).cbz", "#1.cbr", "(Vol. 3).cbz", "a - 01 of 2.zip", "v\xff1.epub"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		m := parseFilename(name)
		if !utf8.ValidString(m.Title) || !utf8.ValidString(m.Series) {
			t.Errorf("invalid UTF-8: %q %q", m.Title, m.Series)
		}
		if strings.TrimSpace(m.Title) != m.Title || strings.TrimSpace(m.Series) != m.Series {
			t.Errorf("not trimmed: %q %q", m.Title, m.Series)
		}
		if m.SeriesIndex < 0 || m.SeriesIndex > 9999.99 {
			t.Errorf("SeriesIndex = %v", m.SeriesIndex)
		}
		if m.Title == "" && m.Series != "" {
			t.Errorf("a series %q without a title", m.Series)
		}
	})
}
