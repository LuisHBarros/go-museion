// Package web serves the web app, which `npm run build` leaves in dist. Without it, as
// after a plain `go build`, the server has the API only.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed all:dist
var embedded embed.FS

const (
	index = "index.html"
	// assets has the files with a hash in their name: a new version has a new name.
	assets = "assets/"
)

// contentSecurityPolicy is for the whole app. The frame that shows an EPUB inherits it,
// so a book cannot load anything from outside or run a script of its own either. Books
// need the styles in their text, and blob: for the files unpacked from them.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline' blob:; " +
	"img-src 'self' blob: data:; font-src 'self' blob: data:; media-src blob:; connect-src 'self' blob:; " +
	"worker-src 'self'; frame-src 'self' blob:; manifest-src 'self'; form-action 'self'; base-uri 'self'; frame-ancestors 'none'"

type file struct {
	body []byte
	etag string
}

type handler map[string]file

// Handler returns the handler of the embedded app, or nil if it was not built.
func Handler() (http.Handler, error) {
	dist, err := fs.Sub(embedded, "dist")
	if err != nil {
		return nil, err
	}
	return newHandler(dist)
}

func newHandler(dist fs.FS) (http.Handler, error) {
	if _, err := fs.Stat(dist, index); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	h := handler{}
	err := fs.WalkDir(dist, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		body, err := fs.ReadFile(dist, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		h[name] = file{body: body, etag: `"` + hex.EncodeToString(sum[:16]) + `"`}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return h, nil
}

// ServeHTTP answers with the file of the path. The app draws its own pages, so any other
// path gets index.html, except under assets: a page of an older version asks there for
// files that are gone, and HTML in their place would only confuse it.
func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	f, ok := h[name]
	if !ok {
		if strings.HasPrefix(name, assets) {
			http.NotFound(w, r)
			return
		}
		name = index
		f = h[index]
	}
	header := w.Header()
	header.Set("Cache-Control", "no-cache")
	if strings.HasPrefix(name, assets) {
		header.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	header.Set("Content-Type", contentType(name))
	header.Set("Content-Security-Policy", contentSecurityPolicy)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("ETag", f.etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
}

// contentType does not depend on the machine, as mime alone does, for what the app has.
func contentType(name string) string {
	switch ext := path.Ext(name); ext {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".webmanifest":
		return "application/manifest+json"
	case ".woff2":
		return "font/woff2"
	default:
		if t := mime.TypeByExtension(ext); t != "" {
			return t
		}
		return "application/octet-stream"
	}
}
