package metadata

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"io"
	"math"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// entry is one file of a test archive.
type entry struct {
	name string
	body string
}

func zipOf(t testing.TB, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// lyingZip has one entry that claims to be 100 bytes but expands to size bytes.
func lyingZip(t *testing.T, name string, size int, others ...entry) []byte {
	t.Helper()
	var packed, buf bytes.Buffer
	fw, err := flate.NewWriter(&packed, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(fw, strings.Repeat("a", size)); err != nil {
		t.Fatal(err)
	}
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateRaw(&zip.FileHeader{
		Name: name, Method: zip.Deflate,
		CompressedSize64: uint64(packed.Len()), UncompressedSize64: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(packed.Bytes()); err != nil {
		t.Fatal(err)
	}
	for _, e := range others {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mustParse(t *testing.T, p Parser, data []byte) *Metadata {
	t.Helper()
	m, err := p.Parse(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return m
}

func dateOf(y int, m time.Month, d int) *time.Time {
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return &t
}

func checkMetadata(t *testing.T, got *Metadata, want Metadata) {
	t.Helper()
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("got  %+v (published %v)\nwant %+v (published %v)", *got, got.PublishedAt, want, want.PublishedAt)
	}
}

func checkDate(t *testing.T, got, want *time.Time) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PublishedAt = %v, want %v", got, want)
	}
}

// gapReader is a file of head, gap zero bytes and tail, so that tests can have
// huge files without storing them.
type gapReader struct {
	head []byte
	gap  int64
	tail []byte
}

func (g *gapReader) size() int64 { return int64(len(g.head)) + g.gap + int64(len(g.tail)) }

func (g *gapReader) ReadAt(p []byte, off int64) (int, error) {
	clear(p)
	tailStart := int64(len(g.head)) + g.gap
	if off < int64(len(g.head)) {
		copy(p, g.head[off:])
	}
	if end := off + int64(len(p)); end > tailStart {
		skip := max(tailStart-off, 0)
		copy(p[skip:], g.tail[max(off-tailStart, 0):])
	}
	if left := g.size() - off; int64(len(p)) > left {
		return int(max(left, 0)), io.EOF
	}
	return len(p), nil
}

// allocated is how many bytes f allocates in total, freed or not.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func checkMemory(t *testing.T, limit uint64, f func()) {
	t.Helper()
	if n := allocated(f); n > limit {
		t.Errorf("allocated %d KB, want at most %d KB", n>>10, limit>>10)
	}
}

func checkCanceled(t *testing.T, p Parser, data []byte) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Parse(ctx, bytes.NewReader(data), int64(len(data))); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

// checkTruncated cuts data at many lengths; a Parser may fail but not panic.
func checkTruncated(t *testing.T, p Parser, data []byte) {
	t.Helper()
	for n := 0; n < len(data); n += 1 + len(data)/300 {
		m, err := p.Parse(context.Background(), bytes.NewReader(data[:n]), int64(n))
		if err == nil && m == nil {
			t.Fatalf("cut at %d: no metadata and no error", n)
		}
	}
}

func fuzzParser(f *testing.F, p Parser) {
	f.Helper()
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := p.Parse(context.Background(), bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		if len(m.Cover) > maxCoverBytes {
			t.Errorf("cover of %d bytes", len(m.Cover))
		}
		if math.IsNaN(m.SeriesIndex) || math.IsInf(m.SeriesIndex, 0) || m.SeriesIndex < 0 {
			t.Errorf("series index %v", m.SeriesIndex)
		}
	})
}

var errDisk = errors.New("disk error")

// failingReader fails after it has been read n times.
type failingReader struct {
	io.ReaderAt
	n int
}

func (r *failingReader) ReadAt(p []byte, off int64) (int, error) {
	if r.n--; r.n < 0 {
		return 0, errDisk
	}
	return r.ReaderAt.ReadAt(p, off)
}

// checkReadError checks that a Parser does not take a disk error for damage.
func checkReadError(t *testing.T, p Parser, data []byte) {
	t.Helper()
	for n := range 1000 {
		r := &failingReader{bytes.NewReader(data), n}
		_, err := p.Parse(context.Background(), r, int64(len(data)))
		if r.n >= 0 {
			if err != nil || n == 0 {
				t.Errorf("after %d reads: %v", n, err)
			}
			return
		}
		if !errors.Is(err, errDisk) {
			t.Errorf("failure after %d reads: err = %v, want errDisk", n, err)
		}
	}
}
