package auth

import (
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/limit"
	"go-museion/internal/platform/router"
)

// Handler exposes the auth service over HTTP.
type Handler struct {
	trusted []netip.Prefix
	svc     *Service
	log     *slog.Logger
}

// NewHandler returns a Handler for svc. Clients only see a generic message for
// unexpected errors; the cause goes to log.
func NewHandler(svc *Service, log *slog.Logger, trusted ...netip.Prefix) *Handler {
	return &Handler{trusted: trusted, svc: svc, log: log}
}

// Routes registers the auth endpoints on mux:
//
//	POST /auth/register  {username, email, password, setup_token} -> 201 user; 403
//	                     for the first user without the right setup_token, and once
//	                     a user exists, unless registration is open
//	POST /auth/login     {username, password, cookie} -> 200 {token, expires_at};
//	                     429 with Retry-After during a lockout. With cookie, the token
//	                     is in a cookie instead; 400 if the browser would drop it,
//	                     because the page is not on HTTPS
//	POST /auth/logout    Authorization: Bearer <token> -> 204
//	DELETE /auth/sessions  Authorization: Bearer <token> -> 204; ends every session of
//	                     the user, this one included
//	GET  /auth/me        Authorization: Bearer <token> -> 200 user
//
// and those for sudo under /admin, which adminRoutes lists.
func (h *Handler) Routes(mux router.Router) {
	mux.HandleFunc("POST /auth/register", h.register)
	mux.HandleFunc("POST /auth/login", h.login)
	mux.HandleFunc("POST /auth/logout", h.logout)
	mux.Handle("GET /auth/me", h.RequireAuth(http.HandlerFunc(h.me)))
	mux.Handle("POST /auth/password", h.RequireAuth(http.HandlerFunc(h.changePassword)))
	mux.Handle("DELETE /auth/sessions", h.RequireAuth(http.HandlerFunc(h.logoutEverywhere)))
	h.adminRoutes(mux)
}

type registerRequest struct {
	Username   string `json:"username"`
	Email      string `json:"email"`
	Password   string `json:"password"`
	SetupToken string `json:"setup_token"` // only for the first account
}

// userResponse is what clients see of a User: never the password hash.
type userResponse struct {
	ServerName string    `json:"server_name,omitempty"`
	ID         int64     `json:"id"`
	Username   string    `json:"username"`
	Email      string    `json:"email"`
	Role       Role      `json:"role"`
	CreatedAt  time.Time `json:"created_at"`
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	u, err := h.svc.Register(r.Context(), req.Username, req.Email, req.Password, req.SetupToken)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusCreated, toUserResponse(u))
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFromContext(r.Context())
	response := toUserResponse(u)
	response.ServerName = h.svc.opts.Current().ServerName
	httpjson.Write(w, http.StatusOK, response)
}

func toUserResponse(u *User) userResponse {
	return userResponse{
		ID:        u.ID,
		Username:  u.Username,
		Email:     u.Email,
		Role:      u.Role,
		CreatedAt: u.CreatedAt,
	}
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	// Cookie asks for the token in a cookie, for browsers, and not in the answer, where
	// scripts could read it.
	Cookie bool `json:"cookie"`
}

type loginResponse struct {
	Token     string    `json:"token,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if req.Cookie && r.Header.Get(clientHeader) == "" { // or a site could log its visitors in as someone else
		missingClientHeader(w)
		return
	}
	if req.Cookie && dropsSecureCookies(r) { // or the login works and the next request does not
		httpjson.Error(w, http.StatusBadRequest, "logging in from a browser needs HTTPS: over plain HTTP it does not keep the session cookie")
		return
	}
	token, session, err := h.svc.Login(r.Context(), req.Username, req.Password, h.clientIP(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store") // the body carries a credential
	if req.Cookie {
		setSessionCookie(w, token, session.ExpiresAt)
		token = ""
	}
	httpjson.Write(w, http.StatusOK, loginResponse{Token: token, ExpiresAt: session.ExpiresAt})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	token, ok := requireSessionToken(w, r)
	if !ok {
		return
	}
	if err := h.svc.Logout(r.Context(), token); err != nil {
		h.fail(w, r, err)
		return
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) logoutEverywhere(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFromContext(r.Context()) // RequireAuth already checked it
	if err := h.svc.LogoutEverywhere(r.Context(), u.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) trusts(ip netip.Addr) bool {
	return slices.ContainsFunc(h.trusted, func(p netip.Prefix) bool { return p.Contains(ip.Unmap()) })
}

func (h *Handler) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !h.trusts(ip) {
		return host
	}
	chain := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for _, part := range slices.Backward(chain) {
		addr, err := netip.ParseAddr(strings.TrimSpace(part))
		if err != nil || addr.Zone() != "" {
			return host
		}
		if !h.trusts(addr) {
			return addr.Unmap().String()
		}
	}
	return host
}

// bearerToken reads "Authorization: Bearer <token>".
func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	return token, token != ""
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var req changePasswordRequest
	if !httpjson.Decode(w, r, &req) {
		return
	}
	token, _, _ := sessionToken(r) // RequireAuth already checked it
	if err := h.svc.ChangePassword(r.Context(), token, req.CurrentPassword, req.NewPassword); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fail maps service errors to HTTP status codes. Anything unexpected is
// logged and answered with a generic 500 so internals don't leak.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	var locked *LockedOutError
	switch {
	case errors.As(err, &locked):
		secs := int(math.Ceil(locked.RetryAfter.Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(max(secs, 1)))
		httpjson.Error(w, http.StatusTooManyRequests, "too many failed logins, try again later")
	case errors.Is(err, limit.ErrBusy):
		w.Header().Set("Retry-After", "5")
		httpjson.Error(w, http.StatusServiceUnavailable, "the server is busy, try again later")
	case errors.Is(err, ErrSetupToken):
		httpjson.Error(w, http.StatusForbidden, "a valid setup token is required")
	case errors.Is(err, ErrRegistrationClosed):
		httpjson.Error(w, http.StatusForbidden, "registration is closed")
	case errors.Is(err, ErrInvalidCredentials):
		httpjson.Error(w, http.StatusUnauthorized, "invalid credentials")
	case errors.Is(err, ErrUserNotFound):
		httpjson.Error(w, http.StatusNotFound, "user not found")
	case errors.Is(err, ErrLastSudo):
		httpjson.Error(w, http.StatusConflict, "the server needs at least one active sudo")
	case errors.Is(err, ErrOwnAccount):
		httpjson.Error(w, http.StatusConflict, "you cannot disable or delete your own account")
	case errors.Is(err, ErrInvalidRole), errors.Is(err, ErrEmptyRoleOnUser):
		httpjson.Error(w, http.StatusBadRequest, "role must be user or sudo")
	case errors.Is(err, ErrUserExists):
		httpjson.Error(w, http.StatusConflict, "username or email already taken")
	case errors.Is(err, ErrEmptyUsernameOnUser):
		httpjson.Error(w, http.StatusBadRequest, "username is required")
	case errors.Is(err, ErrEmptyEmailOnUser):
		httpjson.Error(w, http.StatusBadRequest, "email is required")
	case errors.Is(err, ErrMinUsernameLength):
		httpjson.Error(w, http.StatusBadRequest, "username is too short")
	case errors.Is(err, ErrMaxUsernameLength):
		httpjson.Error(w, http.StatusBadRequest, "username is too long")
	case errors.Is(err, ErrMinEmailLength):
		httpjson.Error(w, http.StatusBadRequest, "email is too short")
	case errors.Is(err, ErrMaxEmailLength):
		httpjson.Error(w, http.StatusBadRequest, "email is too long")
	case errors.Is(err, ErrInvalidEmail):
		httpjson.Error(w, http.StatusBadRequest, "invalid email address")
	case errors.Is(err, ErrWeakPassword):
		httpjson.Error(w, http.StatusBadRequest, "password is too weak")
	case errors.Is(err, ErrPasswordTooLong):
		httpjson.Error(w, http.StatusBadRequest, "password is too long")
	case errors.Is(err, ErrUsernameHasAccent):
		httpjson.Error(w, http.StatusBadRequest, "username has accent")
	case errors.Is(err, ErrUsernameSpecialChar):
		httpjson.Error(w, http.StatusBadRequest, "username has special characters")
	default:
		h.log.ErrorContext(r.Context(), "auth request failed",
			"method", r.Method, "path", r.URL.Path, "err", err)
		httpjson.Error(w, http.StatusInternalServerError, "internal error")
	}
}
