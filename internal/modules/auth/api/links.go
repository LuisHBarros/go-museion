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

type linkedBookKey struct{}

// WithLinkedBook returns a context that carries the uid of the book that the signed link
// of the request is for. The guard of the links calls it, once it has checked the link.
func WithLinkedBook(ctx context.Context, bookUID string) context.Context {
	return context.WithValue(ctx, linkedBookKey{}, bookUID)
}

// LinkedBook returns the uid of the only book that the request may read, or "" if no
// signed link let it through. The id in the URL is not enough: another book can have got
// it since the guard checked the link.
func LinkedBook(ctx context.Context) string {
	uid, _ := ctx.Value(linkedBookKey{}).(string)
	return uid
}
