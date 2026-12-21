package comic

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"testing"
)

type repeatByte struct{}

func (repeatByte) Read(p []byte) (int, error) { return len(p), nil }

func TestReadPageLimit(t *testing.T) {
	if data, err := ReadPage(io.LimitReader(repeatByte{}, (50<<20)+1)); !errors.Is(err, ErrLimit) || data != nil {
		t.Fatal(len(data), err)
	}
}

func TestNames(t *testing.T) {
	if !IsImage("a.GIF") || IsImage("a/.hidden/b.jpeg") || IsImage("Thumbs.db") || !NaturalLess("p2.jpg", "p10.jpg") {
		t.Fatal("image order or filtering")
	}
}

// A seek-only object records reads on the second request. The index must not
// retain the first request's reader or fetch the central directory again.
type seekOnly struct {
	io.ReadSeeker
	end int64
}

func (s *seekOnly) Read(p []byte) (int, error) {
	pos, err := s.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	if pos+int64(len(p)) > s.end {
		return 0, errors.New("read past first entry")
	}
	return s.ReadSeeker.Read(p)
}

func TestCachedZipIndex(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for _, name := range []string{"2.jpg", "10.jpg"} {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(bytes.Repeat([]byte(name), 800)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	size := int64(buf.Len())
	pages, err := Index(t.Context(), bytes.NewReader(buf.Bytes()), size, "cbz")
	if err != nil || len(pages) != 2 {
		t.Fatal(err)
	}
	r := ReaderAt(&seekOnly{bytes.NewReader(buf.Bytes()), 4100})
	rc, err := Open(t.Context(), r, size, "cbz", pages[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	data, err := ReadPage(rc)
	if err != nil || !bytes.Equal(data, bytes.Repeat([]byte("2.jpg"), 800)) {
		t.Fatal(len(data), err)
	}
}
