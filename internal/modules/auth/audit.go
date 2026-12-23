package auth

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/httpjson"
)

// auditRetention is how long the audit log keeps an entry.
const auditRetention = 180 * 24 * time.Hour

// The actions in the audit log.
const (
	actionCreateUser    = "create_user"
	actionSetRole       = "set_role"
	actionDisableUser   = "disable_user"
	actionEnableUser    = "enable_user"
	actionResetPassword = "reset_password"
	actionDeleteUser    = "delete_user"
)

// Actor is the sudo who asks for a change, and from where.
type Actor struct {
	ID       int64
	Username string
	ClientIP string
}

// AuditEntry is one change that sudo made to an account. The names are those at the
// time, so the entry makes sense after the users are gone. Detail is the new value of
// what changed, if it says more than Action. It must not hold a password or a token.
type AuditEntry struct {
	ID         int64     `json:"id"`
	CreatedAt  time.Time `json:"created_at"`
	ActorID    int64     `json:"actor_id"`
	ActorName  string    `json:"actor_name"`
	Action     string    `json:"action"`
	TargetID   int64     `json:"target_id"`
	TargetName string    `json:"target_name"`
	Detail     string    `json:"detail"`
	ClientIP   string    `json:"client_ip"`
}

// Audit adds an entry to the audit log. Call it in the transaction of the change, so
// that there is never one without the other.
func (r *Repository) Audit(ctx context.Context, by Actor, action string, target *User, detail string) error {
	_, err := r.d.Exec(ctx, r.db, `INSERT INTO audit_log
		(created_at, actor_id, actor_name, action, target_id, target_name, detail, client_ip) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		db.Now(), by.ID, by.Username, action, target.ID, target.Username, detail, by.ClientIP)
	if err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}
	return nil
}

// ListAudit returns one page of the audit log, the newest entry first.
func (r *Repository) ListAudit(ctx context.Context, limit, offset int) ([]AuditEntry, error) {
	rows, err := r.d.Query(ctx, r.db, `SELECT id, created_at, actor_id, actor_name, action, target_id, target_name, detail, client_ip
		FROM audit_log ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list audit log: %w", err)
	}
	defer func() { _ = rows.Close() }()
	entries := make([]AuditEntry, 0) // never nil, so no items is [] and not null
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.ActorID, &e.ActorName, &e.Action, &e.TargetID, &e.TargetName,
			&e.Detail, &e.ClientIP); err != nil {
			return nil, fmt.Errorf("list audit log: %w", err)
		}
		e.CreatedAt = e.CreatedAt.UTC() // Postgres returns the zone of the server's machine
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list audit log: %w", err)
	}
	return entries, nil
}

// CountAudit returns how many entries the audit log has.
func (r *Repository) CountAudit(ctx context.Context) (n int64, err error) {
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count audit log: %w", err)
	}
	return n, nil
}

// DeleteAuditBefore removes the entries older than t, which must be UTC as in
// DeleteExpiredSessions, and returns how many.
func (r *Repository) DeleteAuditBefore(ctx context.Context, t time.Time) (int64, error) {
	res, err := r.d.Exec(ctx, r.db, `DELETE FROM audit_log WHERE created_at < ?`, t.UTC())
	if err != nil {
		return 0, fmt.Errorf("delete old audit log: %w", err)
	}
	return res.RowsAffected()
}

// ListAudit returns one page of the audit log, the newest entry first, and how many
// entries there are in all.
func (s *Service) ListAudit(ctx context.Context, limit, offset int) (entries []AuditEntry, total int64, err error) {
	repo := NewRepository(s.conn, s.dialect)
	if total, err = repo.CountAudit(ctx); err != nil {
		return nil, 0, err
	}
	if entries, err = repo.ListAudit(ctx, limit, offset); err != nil {
		return nil, 0, err
	}
	return entries, total, nil
}

// PurgeAudit deletes the entries of the audit log older than auditRetention and returns
// how many.
func (s *Service) PurgeAudit(ctx context.Context) (int64, error) {
	return NewRepository(s.conn, s.dialect).DeleteAuditBefore(ctx, db.Now().Add(-auditRetention))
}

func (h *Handler) listAudit(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := httpjson.Page(w, r, defaultUsersPageSize)
	if !ok {
		return
	}
	entries, total, err := h.svc.ListAudit(r.Context(), limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpjson.Write(w, http.StatusOK, httpjson.List[AuditEntry]{Items: entries, Total: total})
}
