package collections

import "errors"

// Errors callers can check for with errors.Is:
//   - ErrNotFound: the user has no collection with the id. It may exist and belong
//     to someone else; callers are not told.
//   - ErrBookNotFound: there is no book with the id.
//   - ErrNameTaken: the user already has a collection with the name.
//   - ErrTooManyCollections, ErrTooManyBooks: a limit is reached.
var (
	ErrNotFound           = errors.New("collections: not found")
	ErrBookNotFound       = errors.New("collections: book not found")
	ErrNameTaken          = errors.New("collections: name already taken")
	ErrTooManyCollections = errors.New("collections: the user has too many collections")
	ErrTooManyBooks       = errors.New("collections: the collection has too many books")
)

// InputError means a field has a value that is not accepted. The message is safe
// to show to clients.
type InputError struct {
	Field  string
	Reason string
}

func (e *InputError) Error() string { return e.Field + " " + e.Reason }
