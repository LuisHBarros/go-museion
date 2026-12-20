package metadata

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// finishesSoon fails if fn needs far longer than it should. The inputs below took
// minutes before the work was bounded.
func finishesSoon(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("takes too long")
	}
}

func TestPlainTextIsLinear(t *testing.T) {
	for _, piece := range []string{"<style <!---->", "<script <!---->", "<!--", "<style>", "<a ", "</", "<"} {
		t.Run(piece, func(t *testing.T) {
			const size = maxXMLBytes / 4 // the race detector makes the whole size slow
			finishesSoon(t, func() { plainText(strings.Repeat(piece, size/len(piece))) })
		})
	}
}

func TestPlainTextDropsIgnoredHTML(t *testing.T) {
	tests := []struct{ in, want string }{
		{"a<!-- x -->b", "a b"},
		{"a<STYLE type='x'>p{}</Style >b", "a b"},
		{"a<script>if (1 < 2) {}</script>b", "a b"},
		{"a<script>x</script", "a x</script"}, // as a browser would not, but nothing is lost
		{"<styled>kept</styled>", "kept"},
		{"a<!-- never closed", "a<!-- never closed"},
		{"é<style>x</style>İ<style>y</style>z", "é İ z"},
	}
	for _, tt := range tests {
		if got := plainText(tt.in); got != tt.want {
			t.Errorf("plainText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestAuthorsAreLimited(t *testing.T) {
	names := make([]string, 80000)
	for i := range names {
		names[i] = "Ann Lee" + strconv.Itoa(i)
	}
	finishesSoon(t, func() {
		if got := uniqueNames(names); len(got) != MaxAuthors {
			t.Errorf("uniqueNames gives %d names, want %d", len(got), MaxAuthors)
		}
		if got := pdfAuthors([]string{strings.Join(names, "; ")}); len(got) != MaxAuthors {
			t.Errorf("pdfAuthors gives %d names, want %d", len(got), MaxAuthors)
		}
	})
}

// A small file can ask for the same large stream again and again.
func TestPDFRepeatedBomb(t *testing.T) {
	f := pdfBook("<< /Title (Bomb) >>", "", "", "", pdfStream("/Filter /FlateDecode", pdfDeflate(make([]byte, pdfMaxDecoded+1<<20))))
	f.objs[2] = strings.Replace(f.objs[2], "/Contents 4 0 R", "/Contents ["+strings.Repeat("7 0 R ", 50000)+"]", 1)
	finishesSoon(t, func() {
		if got := parsePDF(t, f.bytes()).Title; got != "Bomb" {
			t.Errorf("title = %q", got)
		}
	})
}
