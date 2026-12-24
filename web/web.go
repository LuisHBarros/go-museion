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

	"go-museion/internal/platform/router"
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
	name string
	body []byte
	etag string
}

// Dist returns the files of the embedded app. There are none if it was not built.
func Dist() (fs.FS, error) { return fs.Sub(embedded, "dist") }

// Routes registers the app in dist on mux, or nothing if it was not built:
//
//	GET /{$}, GET /app/  -> index.html; the app draws its own pages, all under /app/
//	GET /<file>          -> each file of dist, such as /assets/main-1a2b.js
//
// There is no route for everything else, which would answer in place of the 404 and the
// 405 of the API. A file with the path of a route of the API is a panic at startup.
func Routes(mux router.Router, dist fs.FS) error {
	files, err := readFiles(dist)
	if err != nil {
		return err
	}
	for _, f := range files {
		mux.Handle("GET /"+f.name, f)
		if f.name == index {
			mux.Handle("GET /{$}", f)
			mux.Handle("GET /app/", f)
		}
	}
	return nil
}

// readFiles returns the files of dist, without the hidden ones and those in hidden
// folders, or none if there is no index.html.
func readFiles(dist fs.FS) ([]file, error) {
	if _, err := fs.Stat(dist, index); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var files []file
	err := fs.WalkDir(dist, ".", func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case name != "." && strings.HasPrefix(d.Name(), "."):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			return nil
		}
		body, err := fs.ReadFile(dist, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		files = append(files, file{name: name, body: body, etag: `"` + hex.EncodeToString(sum[:16]) + `"`})
		return nil
	})
	return files, err
}

func (f file) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Cache-Control", "no-cache")
	if strings.HasPrefix(f.name, assets) {
		header.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	header.Set("Content-Type", contentType(f.name))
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
