package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"go-museion/internal/modules/auth/api"
	"go-museion/internal/platform/db"
)

const readerLifetime = time.Hour

// InitReaderKey ensures all instances use the same persistent key.
func (s *Service) InitReaderKey(ctx context.Context) error {
	_, err := s.readerKey(ctx)
	return err
}

// Load once per request so deleting the row immediately revokes existing links.
func (s *Service) readerKey(ctx context.Context) ([]byte, error) {
	var key []byte
	const get = "SELECT signing_key FROM server_secrets WHERE id = 1"
	err := s.conn.QueryRowContext(ctx, get).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		key = make([]byte, 32)
		rand.Read(key)
		const insert = "INSERT INTO server_secrets (id, signing_key) VALUES (1, ?)"
		if s.dialect == db.MySQL {
			_, err = s.dialect.Exec(ctx, s.conn, insert+" ON DUPLICATE KEY UPDATE id = 1", key)
		} else {
			_, err = s.dialect.Exec(ctx, s.conn, insert+" ON CONFLICT (id) DO NOTHING", key)
		}
		if err != nil {
			return nil, err
		}
		err = s.conn.QueryRowContext(ctx, get).Scan(&key)
	}
	if err == nil && len(key) != 32 {
		return nil, errors.New("invalid reader key length")
	}
	return key, err
}

func signature(key []byte, userID, bookID int64, bookUID, kind string, exp int64) string {
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "%d|%d|%s|%s|%d", userID, bookID, bookUID, kind, exp)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// linkRoutes are the routes whose answers have signed links to books.
var linkRoutes = map[string]bool{
	"GET /library/books":      true,
	"GET /library/books/{id}": true,
	"GET /collections/{id}":   true,
	"GET /me/reading":         true,
	"GET /me/favorites":       true,
}

// RequireLibrary is RequireAuth for reads that show books: on linkRoutes, it also
// lets the response sign links to them.
func (h *Handler) RequireLibrary(next http.Handler) http.Handler {
	return h.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !linkRoutes[r.Pattern] {
			next.ServeHTTP(w, r)
			return
		}
		key, err := h.svc.readerKey(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		user, _ := UserFromContext(r.Context())
		exp := time.Now().Add(readerLifetime).Unix()
		ctx := api.WithReaderSigner(r.Context(), func(id int64, bookUID, kind string) string {
			path := kind
			if kind == "page" {
				path = "pages"
			}
			return fmt.Sprintf("/library/books/%d/%s?uid=%d&exp=%d&sig=%s", id, path, user.ID, exp, signature(key, user.ID, id, bookUID, kind, exp))
		})
		w.Header().Set("Cache-Control", "private, no-store")
		next.ServeHTTP(w, r.WithContext(ctx))
	}))
}

// Books tells which book has an id now. The library service has it.
type Books interface {
	// BookUID returns the uid of the book, or "" if there is no such book.
	BookUID(ctx context.Context, bookID int64) (string, error)
}

// RequireReader returns a guard for one kind of book resource. It lets a request
// through with a bearer token, or with a link signed for that resource of the book
// that has the id now, as books tells. The handler must then read that book and no
// other: api.LinkedBook has its uid.
func (h *Handler) RequireReader(books Books) func(kind string, next http.Handler) http.Handler {
	return func(kind string, next http.Handler) http.Handler {
		bearer := h.RequireAuth(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("sig") == "" {
				bearer.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Referrer-Policy", "no-referrer")
			user, bookUID, err := h.checkLink(r, kind, books)
			if errors.Is(err, ErrUserNotFound) {
				bearer.ServeHTTP(w, withoutSignature(r))
				return
			}
			if err != nil {
				h.fail(w, r, err)
				return
			}
			ctx := api.WithLinkedBook(context.WithValue(r.Context(), ctxKey{}, user), bookUID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// withoutSignature returns r without the sig of a link that is not valid, so that the
// handler does not take it for a signed request, which browsers may cache.
func withoutSignature(r *http.Request) *http.Request {
	r = r.Clone(r.Context())
	q := r.URL.Query()
	q.Del("sig")
	r.URL.RawQuery = q.Encode()
	return r
}

// checkLink returns the user a link was signed for and the uid of its book, or
// ErrUserNotFound if the link is not valid, whatever the reason.
func (h *Handler) checkLink(r *http.Request, kind string, books Books) (user *User, bookUID string, err error) {
	q := r.URL.Query()
	userID, e1 := strconv.ParseInt(q.Get("uid"), 10, 64)
	id, e2 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	exp, e3 := strconv.ParseInt(q.Get("exp"), 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || exp <= time.Now().Unix() {
		return nil, "", ErrUserNotFound
	}
	key, err := h.svc.readerKey(r.Context())
	if err != nil {
		return nil, "", err
	}
	bookUID, err = books.BookUID(r.Context(), id)
	if err != nil {
		return nil, "", err
	}
	if bookUID == "" || !hmac.Equal([]byte(signature(key, userID, id, bookUID, kind, exp)), []byte(q.Get("sig"))) {
		return nil, "", ErrUserNotFound
	}
	user, err = NewRepository(h.svc.conn, h.svc.dialect).GetUserByID(r.Context(), userID)
	if err != nil {
		return nil, "", err
	}
	// SQLite can reuse a deleted user's row ID.
	if user.Disabled() || user.CreatedAt.Unix() > exp-int64(readerLifetime/time.Second) {
		return nil, "", ErrUserNotFound
	}
	return user, bookUID, nil
}
