package settings

import "errors"

// Errors callers can check for with errors.Is:
//   - ErrMoveRunning: the settings cannot change, nor a move start, while files
//     are being moved.
//   - ErrCleanupRunning: the same, while files without a book are being deleted.
//   - ErrNoMove: there is no move to cancel.
//   - ErrMoverStopped: the server is shutting down, so no move or cleanup starts.
//   - ErrFilesOnS3: the S3 location cannot change while files are stored there.
//   - ErrS3Active: the S3 settings cannot be removed while S3 is active.
//   - ErrNoCredentials: the environment has no S3 credentials.
//   - ErrTargetNotActive: files can only be moved to the active backend.
var (
	ErrMoveRunning     = errors.New("settings: a move is running")
	ErrCleanupRunning  = errors.New("settings: a cleanup is running")
	ErrNoMove          = errors.New("settings: no move is running")
	ErrMoverStopped    = errors.New("settings: the mover was stopped")
	ErrFilesOnS3       = errors.New("settings: files are stored on S3")
	ErrS3Active        = errors.New("settings: S3 is the active backend")
	ErrNoCredentials   = errors.New("settings: no S3 credentials in the environment")
	ErrTargetNotActive = errors.New("settings: the target is not the active backend")
)

// InputError means a field has a value that is not accepted. The message is safe
// to show to clients.
type InputError struct {
	Field  string
	Reason string
}

func (e *InputError) Error() string { return e.Field + " " + e.Reason }

// CheckError means the S3 bucket could not be reached or written with the new
// settings. The message is meant for the sudo user who changed them.
type CheckError struct{ Err error }

func (e *CheckError) Error() string { return "could not use the S3 bucket: " + e.Err.Error() }

func (e *CheckError) Unwrap() error { return e.Err }
