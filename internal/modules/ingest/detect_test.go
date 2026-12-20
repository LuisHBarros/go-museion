package ingest

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

// detectZip returns the start of a zip whose first entry is stored uncompressed.
func detectZip(t *testing.T, entry, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.CreateHeader(&zip.FileHeader{Name: entry, Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()[:min(buf.Len(), 512)]
}

func TestDetect(t *testing.T) {
	const epubType = "application/epub+zip"
	epub := detectZip(t, "mimetype", epubType)
	plainZip := detectZip(t, "001.jpg", "image")
	// The same entry with an extra field between its name and its content.
	withExtra := append([]byte{}, epub[:38]...)
	binary.LittleEndian.PutUint16(withExtra[28:], 4)
	withExtra = append(append(withExtra, 1, 2, 3, 4), epub[38:]...)
	compressed := append([]byte{}, epub...)
	compressed[8] = 8
	hugeLengths := append([]byte{}, epub...)
	copy(hugeLengths[26:], "\xff\xff\xff\xff")

	rar4 := []byte("Rar!\x1a\x07\x00rest")
	rar5 := []byte("Rar!\x1a\x07\x01\x00rest")

	tests := []struct {
		name string
		head []byte
		file string
		want string // "" means not ok
	}{
		{"pdf", []byte("%PDF-1.7\n"), "a.pdf", "pdf"},
		{"pdf whatever the name", []byte("%PDF-1.7\n"), "a.epub", "pdf"},
		{"pdf after junk", []byte("\xef\xbb\xbf\r\n%PDF-1.4"), "a.pdf", "pdf"},
		{"pdf at the end of the head", []byte(strings.Repeat(" ", 507) + "%PDF-"), "a", "pdf"},
		{"cut pdf magic", []byte("%PDF"), "a.pdf", ""},
		{"only named pdf", []byte("hello"), "a.pdf", ""},

		{"epub", epub, "a.epub", "epub"},
		{"epub named cbz", epub, "a.cbz", "epub"},
		{"epub named docx", epub, "a.docx", "epub"},
		{"epub without a name", epub, "", "epub"},
		{"epub with an extra field", withExtra, "", "epub"},
		{"epub by extension only", plainZip, "a.EPUB", "epub"},
		{"compressed mimetype", compressed, "", ""},
		{"other mimetype", detectZip(t, "mimetype", "application/vnd.oasis.opendocument.text"), "a.odt", ""},
		{"mimetype in another entry", detectZip(t, "mimetypes", epubType), "a.docx", ""},
		{"lengths beyond the head", hugeLengths, "a.docx", ""},
		{"cut zip header", epub[:20], "a.docx", ""},
		{"cut zip header by extension", epub[:4], "a.cbz", "cbz"},

		{"cbz", plainZip, "a.cbz", "cbz"},
		{"cbz upper case", plainZip, "A.CBZ", "cbz"},
		{"zip named cbr", plainZip, "a.cbr", "cbz"},
		{"zip", plainZip, "a.zip", "cbz"},
		{"zip named rar", plainZip, "a.rar", "cbz"},
		{"docx", plainZip, "a.docx", ""},
		{"zip without an extension", plainZip, "cbz", ""},
		{"zip with a pdf inside", detectZip(t, "a.pdf", "%PDF-1.7"), "a.docx", ""},
		{"comic with a pdf inside", detectZip(t, "a.pdf", "%PDF-1.7"), "a.cbz", "cbz"},
		{"empty zip", []byte("PK\x05\x06"), "a.cbz", ""},

		{"rar4", rar4, "a.cbr", "cbr"},
		{"rar5", rar5, "a.cbr", "cbr"},
		{"rar named cbz", rar5, "a.cbz", "cbr"},
		{"rar named rar", rar4, "a.Rar", "cbr"},
		{"rar named zip", rar4, "a.zip", "cbr"},
		{"rar named epub", rar5, "a.epub", ""},
		{"rar without an extension", rar5, "a", ""},
		{"unknown rar version", []byte("Rar!\x1a\x07\x02\x00"), "a.cbr", ""},

		{"empty file", nil, "a.epub", ""},
		{"magic not at the start", append([]byte(" "), plainZip...), "a.cbz", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := detect(tt.head, tt.file)
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("detect = %q, %v, want %q", got, ok, tt.want)
			}
		})
	}
}
