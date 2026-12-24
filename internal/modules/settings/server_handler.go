package settings

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/router"
)

// Users tells whether any account exists. The auth service has it.
type Users interface {
	HasUsers(ctx context.Context) (bool, error)
}

// ServerHandler exposes the server options over HTTP.
type ServerHandler struct {
	opts  *ServerOptions
	users Users
	log   *slog.Logger
}

// NewServerHandler returns a ServerHandler for opts. users tells GET /setup
// whether the first account exists. Clients only see a generic message for
// unexpected errors; the cause goes to log.
func NewServerHandler(opts *ServerOptions, users Users, log *slog.Logger) *ServerHandler {
	return &ServerHandler{opts: opts, users: users, log: log}
}

// Routes registers the server options endpoints on mux. GET /setup is public;
// the others are guarded by canChange:
//
//	GET /setup             -> 200 {needs_setup, setup_token_required, server_name,
//	                          registration_open}
//	GET /settings/server   -> 200 options
//	PUT /settings/server   -> 200 options; every field is replaced, and a null or
//	                          omitted upload_max_mb or scan_interval_minutes
//	                          means the value from the environment; an omitted
//	                          cleanup_interval_hours turns scheduled cleanups off,
//	                          and an omitted or null comic_memory_mb means its default
func (h *ServerHandler) Routes(mux router.Router, canChange func(http.Handler) http.Handler) {
	mux.HandleFunc("GET /setup", h.setup)
	mux.Handle("GET /settings/server", canChange(http.HandlerFunc(h.get)))
	mux.Handle("PUT /settings/server", canChange(http.HandlerFunc(h.update)))
}

// setupResponse is what the first-run screen needs. While no user exists,
// registration is open, whatever the saved mode, but takes the setup token.
type setupResponse struct {
	NeedsSetup         bool   `json:"needs_setup"`
	SetupTokenRequired bool   `json:"setup_token_required"`
	ServerName         string `json:"server_name"`
	RegistrationOpen   bool   `json:"registration_open"`
}

type serverOptionsRequest struct {
	ServerName           string `json:"server_name"`
	RegistrationMode     string `json:"registration_mode"`
	UploadMaxMB          *int64 `json:"upload_max_mb"`
	ScanIntervalMinutes  *int64 `json:"scan_interval_minutes"`
	SessionTTLHours      int    `json:"session_ttl_hours"`
	LoginMaxAttempts     int    `json:"login_max_attempts"`
	LoginLockoutMinutes  int    `json:"login_lockout_minutes"`
	CleanupIntervalHours int    `json:"cleanup_interval_hours"`
	ComicMemoryMB        *int   `json:"comic_memory_mb"`
}

// serverOptionsResponse has the saved options. upload_max_mb and
// scan_interval_minutes are null when the environment's value applies; the
// _effective fields have the value in effect either way.
type serverOptionsResponse struct {
	ServerName                   string    `json:"server_name"`
	RegistrationMode             string    `json:"registration_mode"`
	UploadMaxMB                  *int64    `json:"upload_max_mb"`
	UploadMaxMBEffective         int64     `json:"upload_max_mb_effective"`
	UploadMaxMBCeiling           int64     `json:"upload_max_mb_ceiling"`
	ScanIntervalMinutes          *int64    `json:"scan_interval_minutes"`
	ScanIntervalMinutesEffective int64     `json:"scan_interval_minutes_effective"`
	SessionTTLHours              int       `json:"session_ttl_hours"`
	LoginMaxAttempts             int       `json:"login_max_attempts"`
	LoginLockoutMinutes          int       `json:"login_lockout_minutes"`
	CleanupIntervalHours         int       `json:"cleanup_interval_hours"`
	ComicMemoryMB                int       `json:"comic_memory_mb"`
	UpdatedAt                    time.Time `json:"updated_at"`
}

func (h *ServerHandler) setup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	hasUsers, err := h.users.HasUsers(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	cur := h.opts.Current()
	httpjson.Write(w, http.StatusOK, setupResponse{
		NeedsSetup:         !hasUsers,
		SetupTokenRequired: !hasUsers,
		ServerName:         cur.ServerName,
		RegistrationOpen:   !hasUsers || cur.RegistrationOpen,
	})
}

func (h *ServerHandler) get(w http.ResponseWriter, r *http.Request) {
	saved, err := h.opts.Saved(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.write(w, &saved)
}

func (h *ServerHandler) update(w http.ResponseWriter, r *http.Request) {
	var req serverOptionsRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	comicMemoryMB := settingsapi.DefaultComicMemoryMB
	if req.ComicMemoryMB != nil {
		comicMemoryMB = *req.ComicMemoryMB
	}
	saved, err := h.opts.Update(r.Context(), SavedServerOptions{
		ServerName:           req.ServerName,
		RegistrationMode:     req.RegistrationMode,
		UploadMaxMB:          req.UploadMaxMB,
		ScanIntervalMinutes:  req.ScanIntervalMinutes,
		SessionTTLHours:      req.SessionTTLHours,
		LoginMaxAttempts:     req.LoginMaxAttempts,
		LoginLockoutMinutes:  req.LoginLockoutMinutes,
		CleanupIntervalHours: req.CleanupIntervalHours,
		ComicMemoryMB:        comicMemoryMB,
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.InfoContext(r.Context(), "server options changed",
		"registration_mode", saved.RegistrationMode, "session_ttl_hours", saved.SessionTTLHours)
	h.write(w, &saved)
}

func (h *ServerHandler) write(w http.ResponseWriter, s *SavedServerOptions) {
	httpjson.Write(w, http.StatusOK, serverOptionsResponse{
		ServerName:                   s.ServerName,
		RegistrationMode:             s.RegistrationMode,
		UploadMaxMB:                  s.UploadMaxMB,
		UploadMaxMBEffective:         s.effectiveUploadMaxMB(h.opts.env),
		UploadMaxMBCeiling:           h.opts.UploadCeilingMB(),
		ScanIntervalMinutes:          s.ScanIntervalMinutes,
		ScanIntervalMinutesEffective: int64(s.effectiveScanInterval(h.opts.env) / time.Minute),
		SessionTTLHours:              s.SessionTTLHours,
		LoginMaxAttempts:             s.LoginMaxAttempts,
		LoginLockoutMinutes:          s.LoginLockoutMinutes,
		CleanupIntervalHours:         s.CleanupIntervalHours,
		ComicMemoryMB:                s.ComicMemoryMB,
		UpdatedAt:                    s.UpdatedAt,
	})
}

// fail maps service errors to HTTP status codes. Anything unexpected is logged and
// answered with a generic 500 so internals don't leak.
func (h *ServerHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if inputErr, ok := errors.AsType[*InputError](err); ok {
		httpjson.Error(w, http.StatusBadRequest, inputErr.Error())
		return
	}
	h.log.ErrorContext(r.Context(), "server options request failed",
		"method", r.Method, "path", r.URL.Path, "err", err)
	httpjson.Error(w, http.StatusInternalServerError, "internal error")
}
