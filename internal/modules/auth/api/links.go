// Package api exposes request-scoped reader links to the library.
package api

import "context"

type signerKey struct{}

// Signer builds a relative URL for one book and resource kind.
type Signer func(bookID int64, kind string) string

// WithReaderSigner makes the authenticated user's signer available to responses.
func WithReaderSigner(ctx context.Context, sign Signer) context.Context {
	return context.WithValue(ctx, signerKey{}, sign)
}

// ReaderSigner returns nil outside authenticated library reads.
func ReaderSigner(ctx context.Context) Signer {
	sign, _ := ctx.Value(signerKey{}).(Signer)
	return sign
}
