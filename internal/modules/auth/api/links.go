package api

import "context"

type signerKey struct{}

// Signer builds a relative URL for one book and resource kind. bookUID is the uid of
// the book: the link stops working when another book gets its id.
type Signer func(bookID int64, bookUID, kind string) string

// WithReaderSigner makes the authenticated user's signer available to responses.
func WithReaderSigner(ctx context.Context, sign Signer) context.Context {
	return context.WithValue(ctx, signerKey{}, sign)
}

// ReaderSigner returns nil outside the reads that RequireLibrary guards.
func ReaderSigner(ctx context.Context) Signer {
	sign, _ := ctx.Value(signerKey{}).(Signer)
	return sign
}
