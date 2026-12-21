package auth

import (
	"context"
	"errors"
	"net/http"

	"go-museion/internal/modules/auth/api"
	"go-museion/internal/platform/httpjson"
)

type ctxKey struct{}

// UserFromContext returns the user RequireAuth attached to the request.
// ok is false on routes that are not wrapped in RequireAuth.
func UserFromContext(ctx context.Context) (*User, bool) {
	u, ok := ctx.Value(ctxKey{}).(*User)
	return u, ok && u != nil
}

// RequireAuth lets a request through only with a valid, unexpired session
// token in "Authorization: Bearer <token>", and puts its user in the context: for
// this module as UserFromContext returns it, for the others as an api.Principal.
func (h *Handler) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if !ok {
			unauthorized(w, "missing bearer token")
			return
		}
		user, err := h.svc.Authenticate(r.Context(), token)
		if errors.Is(err, ErrSessionNotFound) {
			unauthorized(w, "invalid or expired token")
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, user)
		ctx = api.WithPrincipal(ctx, api.Principal{UserID: user.ID, Role: string(user.Role)})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireRole is RequireAuth plus a minimum role, e.g. RequireRole(RoleSudo).
func (h *Handler) RequireRole(role Role, next http.Handler) http.Handler {
	return h.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _ := UserFromContext(r.Context())
		if !user.Role.AtLeast(role) {
			httpjson.Error(w, http.StatusForbidden, "insufficient role")
			return
		}
		next.ServeHTTP(w, r)
	}))
}

func unauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="museion"`)
	httpjson.Error(w, http.StatusUnauthorized, msg)
}
