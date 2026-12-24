package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/router"
)

const (
	// uploadTimeout is how long each file of an upload may take. The server's
	// own timeouts are far too short for a large book.
	uploadTimeout = 10 * time.Minute
	// maxFilesPerUpload files of the maximum size fit in one upload. More
	// files are fine if they are smaller.
	maxFilesPerUpload = 10
	maxFieldBytes     = 4 << 10
	maxOverheadBytes  = 1 << 20 // multipart headers and fields
)

// internalError is all that a client learns of a failure that is not its own.
const internalError = "internal error"

// What an upload reports for each file that was not added.
const (
	resultDuplicate   = "duplicate"
	resultTooLarge    = "too large"
	resultUnsupported = "unsupported format"
	resultInternal    = internalError
	resultDiskFull    = "not enough free disk space"
	resultLibraryFull = "the library is full"
)

// Handler exposes the ingest service over HTTP.
type Handler struct {
	svc     *Service
	scanner *Scanner
	log     *slog.Logger
}

// NewHandler returns a Handler for svc and scanner. Clients only see a generic
// message for unexpected errors; the cause goes to log.
func NewHandler(svc *Service, scanner *Scanner, log *slog.Logger) *Handler {
	return &Handler{svc: svc, scanner: scanner, log: log}
}

// Routes registers the ingest endpoints on mux, guarded by canWrite:
//
//	POST /library/books/upload  multipart form -> 201 {results: [{name, book_id, error}]}
//	POST /library/scan                         -> 200 {added, skipped, failed}
//	POST /library/covers/retry                 -> 202 {queued}; the covers that could not be
//	                                              made are tried again
//
// The form has one or more "file" parts. A "genre_ids" field, with
// comma-separated ids, applies to all of them and must come first, since the
// files are added as they arrive. Only a few uploads run at once: one more gets 503 before
// its body is read. An upload is not all or nothing: results tells
// what happened to each file, also when the answer is an error.
func (h *Handler) Routes(mux router.Router, canWrite func(http.Handler) http.Handler) {
	mux.Handle("POST /library/books/upload", canWrite(http.HandlerFunc(h.upload)))
	mux.Handle("POST /library/scan", canWrite(http.HandlerFunc(h.scan)))
	mux.Handle("POST /library/covers/retry", canWrite(http.HandlerFunc(h.retryCovers)))
}

// uploadResult is what happened to one file. BookID is the new book or, for a
// duplicate, the one that has the file already.
type uploadResult struct {
	Name   string `json:"name"`
	BookID int64  `json:"book_id,omitempty"`
	Error  string `json:"error,omitempty"`
}

type uploadResponse struct {
	Error   string         `json:"error,omitempty"`
	Results []uploadResult `json:"results"`
}

// requestError ends an upload: the request itself is wrong, not one file. It is the
// answer to send, not an error value.
type requestError struct {
	status int
	msg    string
}

func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	release, err := h.svc.opts.Uploads.Acquire(r.Context())
	if err != nil {
		w.Header().Set("Retry-After", "30")
		httpjson.Error(w, http.StatusServiceUnavailable, "too many uploads at once, try again later")
		return
	}
	defer release()
	r.Body = http.MaxBytesReader(w, r.Body, maxFilesPerUpload*h.svc.maxBytes()+maxOverheadBytes)
	form, err := r.MultipartReader()
	if err != nil {
		httpjson.Error(w, http.StatusBadRequest, "body must be multipart/form-data")
		return
	}
	u := &upload{Handler: h, size: r.ContentLength, deadlines: http.NewResponseController(w), results: []uploadResult{}}
	status, msg := http.StatusCreated, ""
	if err := u.readForm(r.Context(), form); err != nil {
		status, msg = err.status, err.msg
	} else if len(u.results) == 1 {
		status, msg = singleStatus(u.results[0])
	}
	httpjson.Write(w, status, uploadResponse{Error: msg, Results: u.results})
}

// singleStatus is the answer to an upload of one file, whose failure is the
// failure of the whole request. A duplicate is not a failure: the book is there.
func singleStatus(res uploadResult) (status int, msg string) {
	switch res.Error {
	case resultTooLarge:
		return http.StatusRequestEntityTooLarge, res.Error
	case resultUnsupported:
		return http.StatusUnsupportedMediaType, res.Error
	case resultDiskFull, resultLibraryFull:
		return http.StatusInsufficientStorage, res.Error
	case resultInternal:
		return http.StatusInternalServerError, res.Error
	default:
		return http.StatusCreated, ""
	}
}

// upload is the state of one upload request.
type upload struct {
	*Handler
	deadlines *http.ResponseController
	size      int64 // of the whole body, or -1 if it is not known
	genreIDs  []int64
	results   []uploadResult
}

func (u *upload) readForm(ctx context.Context, form *multipart.Reader) *requestError {
	for {
		u.extendDeadlines(ctx)
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return bodyError(err)
		}
		var reqErr *requestError
		switch part.FormName() {
		case "genre_ids":
			reqErr = u.readGenres(part)
		case "file":
			reqErr = u.addFile(ctx, part)
		}
		if reqErr != nil {
			return reqErr
		}
	}
	if len(u.results) == 0 {
		return &requestError{http.StatusBadRequest, "no file"}
	}
	return nil
}

func (u *upload) extendDeadlines(ctx context.Context) {
	deadline := time.Now().Add(uploadTimeout)
	err := errors.Join(u.deadlines.SetReadDeadline(deadline), u.deadlines.SetWriteDeadline(deadline))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		u.log.WarnContext(ctx, "could not extend the deadlines of an upload", "err", err)
	}
}

func (u *upload) readGenres(part io.Reader) *requestError {
	if len(u.results) > 0 {
		return &requestError{http.StatusBadRequest, "genre_ids must come before the files"}
	}
	v, err := io.ReadAll(io.LimitReader(part, maxFieldBytes+1))
	if err != nil {
		return bodyError(err)
	}
	if len(v) > maxFieldBytes {
		return &requestError{http.StatusBadRequest, "genre_ids is too long"}
	}
	for s := range strings.SplitSeq(string(v), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id < 1 {
			return &requestError{http.StatusBadRequest, "genre_ids must be comma-separated ids"}
		}
		u.genreIDs = append(u.genreIDs, id)
	}
	return nil
}

func (u *upload) addFile(ctx context.Context, part *multipart.Part) *requestError {
	res := uploadResult{Name: part.FileName()}
	id, err := u.svc.Ingest(ctx, Source{Name: res.Name, Reader: part, AtMost: u.size}, u.genreIDs)
	u.svc.imported(sourceUpload, err)
	if errors.Is(err, errReadSource) {
		return bodyError(err)
	}
	// Only the genres can be invalid input, and they are the same for every file.
	if inputErr, ok := errors.AsType[*api.InputError](err); ok {
		return &requestError{http.StatusBadRequest, inputErr.Error()}
	}
	duplicate, isDuplicate := errors.AsType[*DuplicateError](err)
	switch {
	case err == nil:
		res.BookID = id
	case isDuplicate:
		res.BookID, res.Error = duplicate.BookID, resultDuplicate
	case errors.Is(err, ErrTooLarge):
		res.Error = resultTooLarge
	case errors.Is(err, ErrUnsupportedFormat):
		res.Error = resultUnsupported
	case errors.Is(err, limit.ErrDiskFull):
		u.log.WarnContext(ctx, "refused an upload", "err", err)
		res.Error = resultDiskFull
	case errors.Is(err, ErrLibraryFull):
		res.Error = resultLibraryFull
	default:
		u.log.ErrorContext(ctx, "could not add an uploaded file", "file", res.Name, "err", err)
		res.Error = resultInternal
	}
	u.results = append(u.results, res)
	return nil
}

// bodyError is the answer to a body that cannot be read to its end.
func bodyError(err error) *requestError {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return &requestError{http.StatusRequestEntityTooLarge, "upload too large"}
	}
	return &requestError{http.StatusBadRequest, "could not read the upload"}
}

func (h *Handler) retryCovers(w http.ResponseWriter, r *http.Request) {
	n, err := h.svc.RetryCovers(r.Context())
	if err != nil {
		h.log.ErrorContext(r.Context(), "could not retry the covers", "err", err)
		httpjson.Error(w, http.StatusInternalServerError, internalError)
		return
	}
	httpjson.Write(w, http.StatusAccepted, struct {
		Queued int64 `json:"queued"`
	}{n})
}

// scan answers once the scan is done, which can take hours the first time. It
// stops if the client goes away.
func (h *Handler) scan(w http.ResponseWriter, r *http.Request) {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		h.log.WarnContext(r.Context(), "could not extend the deadline of a scan", "err", err)
	}
	res, err := h.scanner.Scan(r.Context())
	switch {
	case errors.Is(err, ErrScanRunning):
		httpjson.Error(w, http.StatusConflict, "a scan is already running")
	case errors.Is(err, ErrScannerStopped):
		httpjson.Error(w, http.StatusServiceUnavailable, "the server is shutting down")
	case noRoom(err):
		h.log.WarnContext(r.Context(), "scan stopped", "err", err)
		httpjson.Error(w, http.StatusInsufficientStorage, "the scan stopped: there is no room for more books")
	case err != nil:
		h.log.ErrorContext(r.Context(), "scan failed", "err", err)
		httpjson.Error(w, http.StatusInternalServerError, internalError)
	default:
		httpjson.Write(w, http.StatusOK, res)
	}
}
