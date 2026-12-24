package api

import (
	"context"
	"errors"
	"fmt"

	"go-museion/internal/platform/db"
)

// Actor is the sudo who asks for a change, and from where.
type Actor struct {
	ID       int64
	Username string
	ClientIP string
}

// AuditTarget is the user that a change is about. The zero value is for a change that is
// not about a user.
type AuditTarget struct {
	ID       int64
	Username string
}

// Audit adds an entry to the audit log for what the user of the request changed, which is
// not about another user. detail says what, such as the names of the options that changed.
// It must not hold a value that could be a secret.
//
// Call it in the transaction of the change, so that there is never one without the other.
// It is an error outside a request that the auth middleware let through.
func Audit(ctx context.Context, tx db.Querier, d db.Dialect, action, detail string) error {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		return errors.New("write audit log: no user in the context")
	}
	return WriteAudit(ctx, tx, d, Actor{ID: p.UserID, Username: p.Username, ClientIP: p.ClientIP}, action, AuditTarget{}, detail)
}

// WriteAudit is Audit for a change made by by, which can be about a user.
func WriteAudit(ctx context.Context, tx db.Querier, d db.Dialect, by Actor, action string, target AuditTarget, detail string) error {
	var targetID *int64
	if target.ID != 0 {
		targetID = &target.ID
	}
	_, err := d.Exec(ctx, tx, `INSERT INTO audit_log
		(created_at, actor_id, actor_name, action, target_id, target_name, detail, client_ip) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		db.Now(), by.ID, by.Username, action, targetID, target.Username, detail, by.ClientIP)
	if err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}
	return nil
}
