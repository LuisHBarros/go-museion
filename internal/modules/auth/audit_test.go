package auth

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/httpjson"
)

func (a *adminTest) audit(t *testing.T, query string) (list httpjson.List[AuditEntry], body string) {
	t.Helper()
	body = a.do(t, a.root, "GET /admin/audit"+query, 200)
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	return list, body
}

func TestAuditLog(t *testing.T) {
	a := newAdminTest(t)
	if _, body := a.audit(t, ""); strings.TrimSpace(body) != `{"items":[],"total":0}` {
		t.Errorf("empty log = %s", body)
	}
	const newPassword = "another-password-2!"
	for _, tt := range []struct {
		request string
		status  int
	}{
		{`POST /admin/users {"username":"carol","email":"carol@example.com","password":"` + newPassword + `","role":"user"}`, 201},
		{`PUT /admin/users/3/role {"role":"sudo"}`, 200},
		{`PUT /admin/users/3/role {"role":"sudo"}`, 200}, // changes nothing, so no entry
		{`PUT /admin/users/3/disabled {"disabled":true}`, 200},
		{`PUT /admin/users/3/disabled {"disabled":true}`, 200},
		{`PUT /admin/users/3/disabled {"disabled":false}`, 200},
		{`PUT /admin/users/3/disabled {"disabled":false}`, 200},
		{`POST /admin/users/3/password {"password":"` + newPassword + `"}`, 204},
		{"DELETE /admin/users/3", 204},
		// What fails leaves no entry.
		{"DELETE /admin/users/3", 404},
		{"DELETE /admin/users/1", 409},
		{`PUT /admin/users/1/role {"role":"user"}`, 409},
		{`POST /admin/users {"username":"alice","email":"alice@example.com","password":"` + newPassword + `","role":"user"}`, 409},
		{`POST /admin/users/2/password {"password":"weak"}`, 400},
	} {
		a.do(t, a.root, tt.request, tt.status)
	}

	list, body := a.audit(t, "")
	got := ""
	for _, e := range list.Items {
		got += e.Action + ":" + e.Detail + " "
		if e.ActorID != 1 || e.ActorName != "root" || e.TargetID == nil || *e.TargetID != 3 || e.TargetName != "carol" ||
			e.ClientIP != testIP || time.Since(e.CreatedAt) > time.Minute {
			t.Errorf("entry = %+v", e)
		}
	}
	if want := "delete_user: reset_password: enable_user: disable_user: set_role:sudo create_user:user "; got != want || list.Total != 6 {
		t.Errorf("log = %q of %d, want %q", got, list.Total, want)
	}
	if strings.Contains(body, newPassword) || strings.Contains(body, "argon2") || strings.Contains(body, a.root) {
		t.Errorf("a secret is in the audit log: %s", body)
	}
	if page, _ := a.audit(t, "?limit=1&offset=4"); len(page.Items) != 1 || page.Items[0].Action != actionSetRole || page.Total != 6 {
		t.Errorf("page = %+v", page)
	}
	a.do(t, a.root, "GET /admin/audit?limit=x", 400)
}

func TestPurgeAudit(t *testing.T) {
	a := newAdminTest(t)
	a.do(t, a.root, `PUT /admin/users/2/role {"role":"sudo"}`, 200)
	for days, name := range map[int]string{179: "recent", 181: "old", 400: "older"} {
		_, err := a.svc.dialect.Exec(t.Context(), a.svc.conn, `INSERT INTO audit_log
			(created_at, actor_id, actor_name, action, target_id, target_name, detail, client_ip) VALUES (?, 1, ?, 'x', 2, 'y', '', '')`,
			db.Now().AddDate(0, 0, -days), name)
		if err != nil {
			t.Fatal(err)
		}
	}
	if n, err := a.svc.PurgeAudit(t.Context()); n != 2 || err != nil {
		t.Errorf("purged %d, %v; want 2", n, err)
	}
	if list, _ := a.audit(t, ""); len(list.Items) != 2 || list.Items[1].ActorName != "recent" {
		t.Errorf("left = %+v", list.Items)
	}
}

func TestLogoutEverywhere(t *testing.T) {
	a := newAdminTest(t)
	phone := a.login(t, "alice", testPassword)
	a.do(t, "unknown", "DELETE /auth/sessions", 401)
	a.do(t, a.user, "DELETE /auth/sessions", 204)
	for name, token := range map[string]string{"this session": a.user, "another": phone} {
		if body := a.do(t, token, "GET /auth/me", 401); !strings.Contains(body, "invalid or expired token") {
			t.Errorf("%s = %s", name, body)
		}
	}
	a.do(t, a.root, "GET /auth/me", 200)
	a.do(t, a.login(t, "alice", testPassword), "GET /auth/me", 200)
	var n int
	if err := a.svc.conn.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sessions").Scan(&n); err != nil || n != 2 {
		t.Error(fmt.Sprint(n, " sessions, want 2 ", err))
	}
}
