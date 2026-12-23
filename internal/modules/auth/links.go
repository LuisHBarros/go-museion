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

func signature(key []byte, uid, id int64, kind string, exp int64) string {
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "%d|%d|%s|%d", uid, id, kind, exp)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// linkRoutes are the routes whose answers have signed links to books.
var linkRoutes = map[string]bool{
	"GET /library/books":      true,
	"GET /library/books/{id}": true,
	"GET /collections/{id}":   true,
	"GET /me/reading":         true,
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
		ctx := api.WithReaderSigner(r.Context(), func(id int64, kind string) string {
			path := kind
			if kind == "page" {
				path = "pages"
			}
			return fmt.Sprintf("/library/books/%d/%s?uid=%d&exp=%d&sig=%s", id, path, user.ID, exp, signature(key, user.ID, id, kind, exp))
		})
		w.Header().Set("Cache-Control", "private, no-store")
		next.ServeHTTP(w, r.WithContext(ctx))
	}))
}

// RequireReader allows signed access only to the specified book resource.
func (h *Handler) RequireReader(kind string, next http.Handler) http.Handler {
	bearer := h.RequireAuth(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sig") == "" {
			bearer.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		user, err := h.signedUser(r, kind)
		if errors.Is(err, ErrUserNotFound) {
			bearer.ServeHTTP(w, r)
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, user)))
	})
}

func (h *Handler) signedUser(r *http.Request, kind string) (*User, error) {
	q := r.URL.Query()
	uid, e1 := strconv.ParseInt(q.Get("uid"), 10, 64)
	id, e2 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	exp, e3 := strconv.ParseInt(q.Get("exp"), 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || exp <= time.Now().Unix() {
		return nil, ErrUserNotFound
	}
	key, err := h.svc.readerKey(r.Context())
	if err != nil {
		return nil, err
	}
	if !hmac.Equal([]byte(signature(key, uid, id, kind, exp)), []byte(q.Get("sig"))) {
		return nil, ErrUserNotFound
	}
	user, err := NewRepository(h.svc.conn, h.svc.dialect).GetUserByID(r.Context(), uid)
	if err != nil {
		return nil, err
	}
	// SQLite can reuse a deleted user's row ID.
	if user.Disabled() || user.CreatedAt.Unix() > exp-int64(readerLifetime/time.Second) {
		return nil, ErrUserNotFound
	}
	return user, nil
}
