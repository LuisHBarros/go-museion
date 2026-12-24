package auth

import (
	"net/http"
	"time"

	"go-museion/internal/platform/httpjson"
	"go-museion/internal/platform/router"
)

const defaultUsersPageSize = 50

// adminRoutes registers the user management endpoints, all for sudo only:
//
//	GET    /admin/users?q=&limit=50&offset=0 -> 200 {items, total}
//	POST   /admin/users {username, email, password, role} -> 201 user
//	PUT    /admin/users/{id}/role      {role}     -> 200 user
//	PUT    /admin/users/{id}/disabled  {disabled} -> 200 user
//	POST   /admin/users/{id}/password  {password} -> 204
//	DELETE /admin/users/{id}                      -> 204
//	GET    /admin/audit?limit=50&offset=0 -> 200 {items, total}, newest first
//
// 409 protects the last active sudo and the sudo's own account.
func (h *Handler) adminRoutes(mux router.Router) {
	for pattern, serve := range map[string]http.HandlerFunc{
		"GET /admin/users":                h.listUsers,
		"POST /admin/users":               h.createUser,
		"PUT /admin/users/{id}/role":      h.setRole,
		"PUT /admin/users/{id}/disabled":  h.setDisabled,
		"POST /admin/users/{id}/password": h.resetPassword,
		"DELETE /admin/users/{id}":        h.deleteUser,
		"GET /admin/audit":                h.listAudit,
	} {
		mux.Handle(pattern, h.RequireRole(RoleSudo, serve))
	}
}

// adminUserResponse is what sudo sees of a User: never the password hash.
type adminUserResponse struct {
	userResponse
	LastLoginAt *time.Time `json:"last_login_at"` // null before the first login
	Disabled    bool       `json:"disabled"`
}

func toAdminUserResponse(u *User) adminUserResponse {
	return adminUserResponse{userResponse: toUserResponse(u), LastLoginAt: u.LastLoginAt, Disabled: u.Disabled()}
}

func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := httpjson.Page(w, r, defaultUsersPageSize)
	if !ok {
		return
	}
	users, total, err := h.svc.ListUsers(r.Context(), r.URL.Query().Get("q"), limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]adminUserResponse, len(users)) // never nil, so no items is [] and not null
	for i, u := range users {
		out[i] = toAdminUserResponse(u)
	}
	httpjson.Write(w, http.StatusOK, httpjson.List[adminUserResponse]{Items: out, Total: total})
}

func (h *Handler) createUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		registerRequest
		Role Role `json:"role"`
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	u, err := h.svc.CreateUser(r.Context(), h.actor(r), req.Username, req.Email, req.Password, req.Role)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.logAdmin(r, "create user", u.ID, "role", u.Role)
	httpjson.Write(w, http.StatusCreated, toAdminUserResponse(u))
}

func (h *Handler) setRole(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Role Role `json:"role"`
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	u, err := h.svc.SetRole(r.Context(), h.actor(r), id, req.Role)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.logAdmin(r, "set role", id, "role", u.Role)
	httpjson.Write(w, http.StatusOK, toAdminUserResponse(u))
}

func (h *Handler) setDisabled(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		// A pointer, so that an empty body does not enable the account.
		Disabled *bool `json:"disabled"`
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if req.Disabled == nil {
		httpjson.Error(w, http.StatusBadRequest, "disabled is required")
		return
	}
	u, err := h.svc.SetDisabled(r.Context(), h.actor(r), id, *req.Disabled)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.logAdmin(r, "set disabled", id, "disabled", u.Disabled())
	httpjson.Write(w, http.StatusOK, toAdminUserResponse(u))
}

func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !httpjson.Decode(w, r, &req) {
		return
	}
	if err := h.svc.ResetPassword(r.Context(), h.actor(r), id, req.Password); err != nil {
		h.fail(w, r, err)
		return
	}
	h.logAdmin(r, "reset password", id)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := httpjson.PathID(w, r, "id")
	if !ok {
		return
	}
	if err := h.svc.DeleteUser(r.Context(), h.actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.logAdmin(r, "delete user", id)
	w.WriteHeader(http.StatusNoContent)
}

// actor returns the sudo who makes the request.
func (h *Handler) actor(r *http.Request) Actor {
	u, _ := UserFromContext(r.Context()) // RequireRole already checked it
	return Actor{ID: u.ID, Username: u.Username, ClientIP: h.clientIP(r)}
}

// logAdmin writes a change that sudo made to the server log too. args must not hold a password.
func (h *Handler) logAdmin(r *http.Request, action string, targetID int64, args ...any) {
	h.log.With(args...).InfoContext(r.Context(), "admin action",
		"actor_id", h.actor(r).ID, "action", action, "target_id", targetID)
}
