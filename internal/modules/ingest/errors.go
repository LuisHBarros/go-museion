package ingest

import (
	"errors"
	"fmt"
)

// Errors callers can check for with errors.Is:
//   - ErrUnsupportedFormat: the file is not an EPUB, PDF, CBZ or CBR.
//   - ErrTooLarge: the file is over the maximum size.
var (
	ErrUnsupportedFormat = errors.New("ingest: unsupported format")
	ErrTooLarge          = errors.New("ingest: file too large")
)

// errReadSource wraps an error that comes from reading the Source, such as a
// client that went away, to tell it from a failure of the server.
var errReadSource = errors.New("ingest: read source")

// DuplicateError means the library already has the same file, as BookID.
type DuplicateError struct{ BookID int64 }

func (e *DuplicateError) Error() string {
	return fmt.Sprintf("ingest: same file as book %d", e.BookID)
}
