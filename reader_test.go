package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type readerLinks struct {
	Cover string `json:"cover_url"`
	File  string `json:"file_url"`
	Pages string `json:"pages_url"`
}

func (s *testServer) read(t *testing.T, path, token string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := jsonRequest(t, "GET", path, "")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	return w
}

func TestReaderFile(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	data := testEPUB(t)
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", data}), token, 201, nil)
	s.stop()
	var links readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), token, 200, &links)
	if links.File == "" || links.Cover == "" {
		t.Fatal(links)
	}
	w := s.read(t, links.File, "", map[string]string{"Range": "bytes=0-99"})
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	if w.Code != 206 || w.Header().Get("Content-Range") != fmt.Sprintf("bytes 0-99/%d", len(data)) || !bytes.Equal(w.Body.Bytes(), data[:100]) || w.Header().Get("ETag") != tag {
		t.Fatal(w.Code, w.Header())
	}
	if w = s.read(t, links.File, "", map[string]string{"If-None-Match": tag}); w.Code != 304 {
		t.Fatal(w.Code)
	}
	s.do(t, jsonRequest(t, "GET", "/library/books/1/file", ""), "", 401, nil)
	s.do(t, jsonRequest(t, "GET", "/library/books/99/file", ""), token, 404, nil)
	w = s.read(t, links.Cover, "", nil)
	if w.Code != 200 || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal(w.Code, w.Header())
	}
	s.do(t, jsonRequest(t, "HEAD", links.Cover+"&size=600", ""), "", 200, nil)
	s.do(t, jsonRequest(t, "GET", links.Cover+"&size=42", ""), "", 400, nil)
	checkSignedCover(t, s, links.Cover, token)
}

// A PUT cannot make the book point at another file, which would lose the real one.
func TestUpdateKeepsFileReadable(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	data := testEPUB(t)
	s.do(t, uploadRequest(t, "", testFile{"hobbit.epub", data}), token, 201, nil)
	s.stop()
	const path = "/library/books/1"
	var book bookAnswer
	s.do(t, jsonRequest(t, "GET", path, ""), token, 200, &book)
	put := func(wantStatus int, change func(*bookAnswer)) {
		t.Helper()
		sent := book
		change(&sent)
		body, err := json.Marshal(sent)
		if err != nil {
			t.Fatal(err)
		}
		s.do(t, jsonRequest(t, "PUT", path, string(body)), token, wantStatus, nil)
		if w := s.read(t, path+"/file", token, nil); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
			t.Errorf("the file answers %d with %d bytes", w.Code, w.Body.Len())
		}
	}
	put(400, func(b *bookAnswer) { b.StorageKey = "gone.epub" })
	put(400, func(b *bookAnswer) { b.Format = "pdf" })
	put(200, func(b *bookAnswer) { b.Title = "Sent back as it came" })
	put(200, func(b *bookAnswer) { b.Format, b.StorageKey = "", "" })
}

func checkSignedCover(t *testing.T, s *testServer, cover, token string) {
	s.openRegistration(t, token)
	other := s.login(t, "reader")
	var links readerLinks
	s.do(t, jsonRequest(t, "GET", "/library/books/1", ""), other, 200, &links)
	u, err := url.Parse(cover)
	if err != nil {
		t.Fatal(err)
	}
	otherURL, err := url.Parse(links.Cover)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(cover, "/1/", "/2/", 1), strings.Replace(cover, "/cover", "/file", 1), strings.Replace(cover, u.Query().Get("sig"), otherURL.Query().Get("sig"), 1), strings.Replace(cover, "exp="+u.Query().Get("exp"), "exp=1", 1)} {
		s.do(t, jsonRequest(t, "GET", bad, ""), "", 401, nil)
	}
	for _, query := range []string{"UPDATE users SET disabled_at = CURRENT_TIMESTAMP WHERE id=1", "DELETE FROM users WHERE id=1", "DELETE FROM server_secrets"} {
		if _, err := s.conn.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
		s.do(t, jsonRequest(t, "GET", cover, ""), "", 401, nil)
	}
	s.do(t, jsonRequest(t, "GET", links.Cover, ""), "", 401, nil)
}

func TestFileHeaders(t *testing.T) {
	s := newTestServer(t)
	token := s.login(t, "owner")
	data := testPDF(t)
	s.do(t, uploadRequest(t, "", testFile{"original.pdf", data}), token, 201, nil)
	path := "/library/books/1/file"
	req := jsonRequest(t, "HEAD", path, "")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	h := w.Header()
	if w.Code != 200 || w.Body.Len() != 0 || h.Get("Content-Type") != "application/pdf" || h.Get("Content-Disposition") != "inline" || h.Get("Content-Security-Policy") != "sandbox" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Length") != fmt.Sprint(len(data)) {
		t.Fatal(w.Code, h)
	}
	w = s.read(t, path+"?download=1", token, nil)
	if w.Header().Get("Content-Disposition") != `attachment; filename="original.pdf"` {
		t.Fatal(w.Header())
	}
}
