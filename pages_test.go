package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/nwaples/rardecode/v2"
)

func TestComicPages(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "reader")
	img := pngImage(t, 2, 3)
	cbz := zipFile(t, testFile{"10.jpg", img}, testFile{"__MACOSX/1.jpg", img}, testFile{"2.jpg", img}, testFile{"a.txt", nil}, testFile{".1.png", img})
	s.do(t, uploadRequest(t, "", testFile{"one.cbz", cbz}, testFile{"two.pdf", testPDF(t)}), token, 201, nil)
	var links readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), token, 200, &links)
	var got struct {
		Count int
		Pages []struct {
			Index int
			Name  string
		}
	}
	s.do(t, jsonRequest(t, "GET", links.Pages, ""), "", 200, &got)
	if got.Count != 2 || len(got.Pages) != 2 || got.Pages[0].Name != "2.jpg" || got.Pages[1].Name != "10.jpg" || got.Pages[1].Index != 1 {
		t.Fatal(got)
	}
	w := s.read(t, strings.Replace(links.Pages, "?", "/0?", 1), "", nil)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), img) || w.Header().Get("Content-Type") != "image/png" {
		t.Fatal(w.Code, w.Header())
	}
	s.do(t, jsonRequest(t, "GET", "/library/books/1/pages/2", ""), token, 404, nil)
	s.do(t, jsonRequest(t, "GET", "/library/books/2/pages", ""), token, 400, nil)
	s.do(t, jsonRequest(t, "GET", "/library/books/1/pages", ""), "", 401, nil)
}

func TestRARPage(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "reader")
	var files []testFile
	for i := range 4 {
		files = append(files, testFile{fmt.Sprintf("%d.png", i), pngImage(t, i+1, 1)})
	}
	data := testCBR(files...)
	s.do(t, uploadRequest(t, "", testFile{"one.cbr", data}), token, 201, nil)
	rr, err := rardecode.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if _, err = rr.Next(); err != nil {
			t.Fatal(err)
		}
	}
	want, err := io.ReadAll(rr)
	if err != nil {
		t.Fatal(err)
	}
	w := s.read(t, "/library/books/1/pages/3", token, nil)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), want) {
		t.Fatal(w.Code, w.Body)
	}
}

func TestPageCountLimit(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "reader")
	files := make([]testFile, 6000)
	for i := range files {
		files[i].name = fmt.Sprintf("%d.jpg", i)
	}
	s.do(t, uploadRequest(t, "", testFile{"many.cbz", zipFile(t, files...)}), token, 201, nil)
	s.do(t, jsonRequest(t, "GET", "/library/books/1/pages", ""), token, 422, nil)
}
