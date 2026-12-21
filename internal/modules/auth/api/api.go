// Package api is what other modules can use of the auth module: who is making the
// current request, and signed links to books for them.
package api

import "context"

// The roles a Principal can have.
const (
	RoleUser = "user"
	RoleSudo = "sudo"
)

// Principal is the user a request was authenticated as.
type Principal struct {
	UserID int64
	Role   string // RoleUser | RoleSudo
}

type ctxKey struct{}

// WithPrincipal returns a context that carries p. The auth middleware calls it;
// other modules only need it in tests.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// PrincipalFrom returns the user of the request. ok is false on routes that are
// not behind the auth middleware.
func PrincipalFrom(ctx context.Context) (p Principal, ok bool) {
	p, ok = ctx.Value(ctxKey{}).(Principal)
	return p, ok
}
