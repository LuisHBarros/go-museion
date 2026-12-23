package ingest

import (
	"errors"
	"fmt"
)

// Errors callers can check for with errors.Is:
//   - ErrUnsupportedFormat: the file is not an EPUB, PDF, CBZ or CBR.
//   - ErrTooLarge: the file is over the maximum size.
//   - ErrLibraryFull: the library would be over its maximum size with the file.
//   - ErrScanRunning: a scan was asked for while another one is running.
//   - ErrScannerStopped: the server is shutting down, so the scan did not finish.
var (
	ErrUnsupportedFormat = errors.New("ingest: unsupported format")
	ErrTooLarge          = errors.New("ingest: file too large")
	ErrLibraryFull       = errors.New("ingest: the library is full")
	ErrScanRunning       = errors.New("ingest: a scan is already running")
	ErrScannerStopped    = errors.New("ingest: the scanner was stopped")
)

// errReadSource wraps an error that comes from reading the Source, such as a
// client that went away, to tell it from a failure of the server.
var errReadSource = errors.New("ingest: read source")

// DuplicateError means the library already has the same file, as BookID.
type DuplicateError struct{ BookID int64 }

func (e *DuplicateError) Error() string {
	return fmt.Sprintf("ingest: same file as book %d", e.BookID)
}
