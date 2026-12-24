// Package api is what other modules can use of the library module.
package api

import (
	"context"
	"errors"
	"path"
	"strconv"
	"time"
)

// Maximum lengths in characters of the text fields of a book and of the names of
// authors, publishers and series.
const (
	MaxNameLength         = 255
	MaxTitleLength        = 500
	MaxISBNLength         = 32
	MaxLanguageLength     = 35
	MaxDescriptionLength  = 10000
	MaxOriginalNameLength = 255
)

// The storage backends that can hold the file or the cover of a book.
const (
	BackendLocal = "local"
	BackendS3    = "s3"
)

// ValidBackend reports whether name is one of the storage backends. The match is
// exact, so "S3" is not valid.
func ValidBackend(name string) bool {
	return name == BackendLocal || name == BackendS3
}

// The prefixes of the storage keys the server chooses: those of imported files and
// of covers. Clients cannot create books there.
const (
	BookKeyPrefix  = "books/"
	CoverKeyPrefix = "covers/"
)

// The widths, in pixels, of the cover files made for a book. A book records the
// key of the large one; the small one sits next to it, as CoverKey names them.
const (
	CoverSmallWidth = 300
	CoverLargeWidth = 600
)

// CoverKey returns the storage key of a cover, in one width, of the book with this uid. The
// version is new each time a cover is made: a file is never overwritten, not even while it
// is being moved. Older covers have no version, or the id of the book; they keep the key
// their book records.
func CoverKey(bookUID, version string, width int) string {
	return CoverKeyPrefix + bookUID + "/" + version + "/" + strconv.Itoa(width) + ".jpg"
}

// CoverKeyNextTo returns the storage key, in another width, of the cover that a book
// records at coverKey.
func CoverKeyNextTo(coverKey string, width int) string {
	return path.Join(path.Dir(coverKey), strconv.Itoa(width)+".jpg")
}

// Errors callers can check for with errors.Is:
//   - ErrNotFound: there is no book with the id.
//   - ErrExists: another book already has the hash or the storage key.
//   - ErrChanged: the book is not as the caller last saw it, so nothing was done.
var (
	ErrNotFound = errors.New("library: not found")
	ErrExists   = errors.New("library: already exists")
	ErrChanged  = errors.New("library: changed meanwhile")
)

// InputError means a field has a value that is not accepted. The message is safe
// to show to clients.
type InputError struct {
	Field  string
	Reason string
}

func (e *InputError) Error() string { return e.Field + " " + e.Reason }

// BookDraft is a book to import. Its authors, publisher and series are names; an
// empty Publisher or Series means it has none. StorageBackend is the backend that
// holds the file at StorageKey; empty means BackendLocal.
type BookDraft struct {
	Title          string
	ISBN           string
	Description    string
	Language       string
	Format         string // epub | pdf | cbz | cbr
	StorageKey     string
	StorageBackend string // local | s3
	SHA256         string // lowercase hex
	SizeBytes      int64
	OriginalName   string
	Authors        []string // main author first
	Publisher      string
	Series         string
	SeriesIndex    float64
	PublishedAt    *time.Time
	GenreIDs       []int64
	// HasCover has the cover of the book made from its file, as soon as possible.
	HasCover bool
}

// CoverJob is a book whose cover has to be made. Attempts is how often that was tried.
type CoverJob struct {
	BookID         int64
	BookUID        string
	Format         string // epub | pdf | cbz | cbr
	StorageKey     string
	StorageBackend string
	Attempts       int
}

// StoredFiles says where the file and the cover of a book are. BookUID tells the book
// from a later one with the same id. CoverKey is empty
// if the book has no cover; CoverBackend then has no meaning.
type StoredFiles struct {
	BookID         int64
	BookUID        string
	StorageKey     string
	StorageBackend string
	CoverKey       string
	CoverBackend   string
}

// MaxSummaries is how many ids Books.Summaries takes in one call.
const MaxSummaries = 200

// BookSummary is what a list of books shows of each one. It is sent to clients as
// it is.
type BookSummary struct {
	ID      int64    `json:"id"`
	Title   string   `json:"title"`
	Slug    string   `json:"slug"`
	Format  string   `json:"format"`  // epub | pdf | cbz | cbr
	Authors []string `json:"authors"` // names, main author first; never nil
	// CoverURL is a signed link to the cover. It is empty if the book has none, and
	// outside the requests that sign links: see auth/api.ReaderSigner.
	CoverURL string `json:"cover_url,omitempty"`
}

// Books is the part of the library that other modules read to show books.
type Books interface {
	// Summaries returns the books with these ids in the same order, with two
	// queries. Unknown ids are skipped. More than MaxSummaries ids is an error.
	Summaries(ctx context.Context, ids []int64) ([]BookSummary, error)
	// BookFormat returns the format and the uid of the book, or ErrNotFound. What
	// is stored because of the format must name the uid: another book, of another
	// format, can get the id meanwhile. It is one lookup by primary key.
	BookFormat(ctx context.Context, bookID int64) (format, bookUID string, err error)
}

// Catalog is the part of the library that creates books from files and keeps
// track of where they are stored. A backend that is not valid, as told by
// ValidBackend, gives an *InputError.
type Catalog interface {
	// BookIDBySHA256 returns the book whose file has this hash, if any.
	BookIDBySHA256(ctx context.Context, sum string) (id int64, found bool, err error)
	// ImportBook finds or creates the authors, publisher and series by slug
	// and creates the book with its links, all in one transaction. Names
	// without a letter or digit are skipped. It returns an *InputError for
	// invalid input, such as an unknown genre, and ErrExists for a duplicate.
	// Later work on this book, and not on the next one with its id, takes the uid.
	ImportBook(ctx context.Context, d BookDraft) (bookID int64, bookUID string, err error)
	// SetCover records the storage key of the book's cover and the backend
	// that holds it, and deletes the cover job of the book, both or neither. It
	// returns ErrNotFound if there is no book with this id and uid, also if
	// another book has the id now.
	SetCover(ctx context.Context, bookID int64, bookUID, coverKey, backend string) error

	// NextCoverJob returns the cover job that has been due for the longest at
	// this time, if any. ImportBook creates the jobs, and they go with their book.
	NextCoverJob(ctx context.Context, now time.Time) (job CoverJob, found bool, err error)
	// SaveCoverJob records the attempts of the job, when to try it next and why the
	// last one failed. A nil next gives up. It does nothing if the job no longer
	// has was attempts, as after a retry, or if the book is gone.
	SaveCoverJob(ctx context.Context, job CoverJob, was int, next *time.Time, lastError string) error
	// DeleteCoverJob drops the job of a book that has no cover.
	DeleteCoverJob(ctx context.Context, job CoverJob) error
	// RetryCoverJobs has the jobs that gave up tried again, and returns how many
	// there are.
	RetryCoverJobs(ctx context.Context) (int64, error)

	// BookFiles returns where the file and cover of the book are, or
	// ErrNotFound.
	BookFiles(ctx context.Context, bookID int64) (StoredFiles, error)
	// FilesToMove returns at most limit books, by id after afterID, whose file
	// or cover is not on the target backend. Start with afterID 0 and go on
	// from the last id returned; an empty result means there are no more.
	FilesToMove(ctx context.Context, target string, afterID int64, limit int) ([]StoredFiles, error)
	// CountFilesToMove returns how many books FilesToMove would return in all.
	CountFilesToMove(ctx context.Context, target string) (int64, error)
	// MoveFile records that the file of book, as FilesToMove returned it, moved to
	// another backend, and MoveCover the same for the cover. They return
	// ErrNotFound if no book has its id, and ErrChanged, changing nothing, if
	// another book has it now, or if the key or the backend is not the same any
	// more. Neither changes the book's updated_at.
	MoveFile(ctx context.Context, book StoredFiles, to string) error
	MoveCover(ctx context.Context, book StoredFiles, to string) error

	// KeysInUse returns which of the storage keys, a few hundred at most, are files
	// or covers of a book on this backend.
	KeysInUse(ctx context.Context, backend string, keys []string) (map[string]bool, error)
	// TotalSize returns the size of the files of all books, in bytes.
	TotalSize(ctx context.Context) (int64, error)
}
