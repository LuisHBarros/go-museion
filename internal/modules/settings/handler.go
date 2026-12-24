package settings

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/router"
	"go-museion/internal/platform/storage"
)

// Handler exposes the settings service over HTTP.
type Handler struct {
	svc *Service
	log *slog.Logger
}

// NewHandler returns a Handler for svc. Clients only see a generic message for
// unexpected errors; the cause goes to log.
func NewHandler(svc *Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// Routes registers the settings endpoints on mux, all guarded by canChange:
//
//	GET    /settings/storage                         -> 200 settings
//	PUT    /settings/storage {active_backend, s3}    -> 200 settings; omitted fields are cleared
//	POST   /settings/storage/migrate {target}        -> 202 move status
//	GET    /settings/storage/migrate                 -> 200 move status
//	DELETE /settings/storage/migrate                 -> 200 move status, once cancelled
//	POST   /settings/storage/cleanup {dry_run, force} -> 202 cleanup status; a dry run
//	                                                    unless dry_run is false
//	GET    /settings/storage/cleanup                 -> 200 cleanup status
//
// The S3 credentials are never shown nor accepted: they come from the server's
// environment. s3_credentials_available tells whether it has them.
func (h *Handler) Routes(mux router.Router, canChange func(http.Handler) http.Handler) {
	mux.Handle("GET /settings/storage", canChange(http.HandlerFunc(h.get)))
	mux.Handle("PUT /settings/storage", canChange(http.HandlerFunc(h.update)))
	mux.Handle("POST /settings/storage/migrate", canChange(http.HandlerFunc(h.startMove)))
	mux.Handle("GET /settings/storage/migrate", canChange(http.HandlerFunc(h.moveStatus)))
	mux.Handle("DELETE /settings/storage/migrate", canChange(http.HandlerFunc(h.cancelMove)))
	mux.Handle("POST /settings/storage/cleanup", canChange(http.HandlerFunc(h.startCleanup)))
	mux.Handle("GET /settings/storage/cleanup", canChange(http.HandlerFunc(h.cleanupStatus)))
}

type s3JSON struct {
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
	Endpoint  string `json:"endpoint"`
	Prefix    string `json:"prefix"`
	PathStyle bool   `json:"path_style"`
}

type storageRequest struct {
	ActiveBackend string `json:"active_backend"`
	S3            s3JSON `json:"s3"`
}

// storageResponse has the saved settings. backend_in_use is where new files go,
// which differs from active_backend when S3 could not be used at startup;
// s3_error then says why.
type storageResponse struct {
	ActiveBackend          string    `json:"active_backend"`
	BackendInUse           string    `json:"backend_in_use"`
	S3                     s3JSON    `json:"s3"`
	S3CredentialsAvailable bool      `json:"s3_credentials_available"`
	S3Error                string    `json:"s3_error,omitempty"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type moveRequest struct {
	Target string `json:"target"`
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	h.writeView(w, r)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var req storageRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	in := StorageSettings{ActiveBackend: req.ActiveBackend, S3: S3Settings(req.S3)}
	if _, err := h.svc.Update(r.Context(), in); err != nil {
		h.fail(w, r, err)
		return
	}
	h.writeView(w, r)
}

func (h *Handler) writeView(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.View(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, storageResponse{
		ActiveBackend:          v.Settings.ActiveBackend,
		BackendInUse:           v.InUse,
		S3:                     s3JSON(v.Settings.S3),
		S3CredentialsAvailable: v.CredentialsAvailable,
		S3Error:                v.Problem,
		UpdatedAt:              v.Settings.UpdatedAt,
	})
}

func (h *Handler) startMove(w http.ResponseWriter, r *http.Request) {
	var req moveRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	status, err := h.svc.StartMove(r.Context(), req.Target)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusAccepted, status)
}

func (h *Handler) moveStatus(w http.ResponseWriter, _ *http.Request) {
	httpjson.Write(w, http.StatusOK, h.svc.MoveStatus())
}

func (h *Handler) cancelMove(w http.ResponseWriter, r *http.Request) {
	status, err := h.svc.CancelMove(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, status)
}

// cleanupRequest has a nil DryRun if the client left it out, which means true.
type cleanupRequest struct {
	DryRun *bool `json:"dry_run"`
	Force  bool  `json:"force"`
}

func (h *Handler) startCleanup(w http.ResponseWriter, r *http.Request) {
	var req cleanupRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	status, err := h.svc.StartCleanup(r.Context(), CleanupOptions{DryRun: req.DryRun == nil || *req.DryRun, Force: req.Force})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusAccepted, status)
}

func (h *Handler) cleanupStatus(w http.ResponseWriter, _ *http.Request) {
	httpjson.Write(w, http.StatusOK, h.svc.CleanupStatus())
}

// fail maps service errors to HTTP status codes. Anything unexpected is logged and
// answered with a generic 500 so internals don't leak.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if inputErr, ok := errors.AsType[*InputError](err); ok {
		httpjson.Error(w, http.StatusBadRequest, inputErr.Error())
		return
	}
	if checkErr, ok := errors.AsType[*CheckError](err); ok {
		httpjson.Error(w, http.StatusBadRequest, checkErr.Error())
		return
	}
	switch {
	case errors.Is(err, ErrMoveRunning):
		httpjson.Error(w, http.StatusConflict, "files are being moved: wait for the move to end or cancel it")
	case errors.Is(err, ErrCleanupRunning):
		httpjson.Error(w, http.StatusConflict, "files without a book are being cleaned up: wait for it to end")
	case errors.Is(err, ErrNoMove):
		httpjson.Error(w, http.StatusConflict, "no move is running")
	case errors.Is(err, ErrMoverStopped):
		httpjson.Error(w, http.StatusServiceUnavailable, "the server is shutting down")
	case errors.Is(err, ErrFilesOnS3):
		httpjson.Error(w, http.StatusConflict,
			"files are stored on S3: make local active and move them to local before changing the bucket, endpoint or prefix")
	case errors.Is(err, ErrS3Active):
		httpjson.Error(w, http.StatusConflict, "S3 is the active backend: make local active before removing the S3 settings")
	case errors.Is(err, ErrNoCredentials):
		httpjson.Error(w, http.StatusConflict,
			"no S3 credentials: set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY in the server's environment")
	case errors.Is(err, ErrTargetNotActive):
		httpjson.Error(w, http.StatusConflict, "files can only be moved to the active backend: make it active first")
	case errors.Is(err, storage.ErrUnknownBackend):
		httpjson.Error(w, http.StatusConflict, "the target backend is not configured")
	default:
		h.log.ErrorContext(r.Context(), "settings request failed",
			"method", r.Method, "path", r.URL.Path, "err", err)
		httpjson.Error(w, http.StatusInternalServerError, "internal error")
	}
}
