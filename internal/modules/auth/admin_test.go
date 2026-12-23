package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// adminTest is the auth endpoints with the users root (id 1, sudo) and alice (id 2).
type adminTest struct {
	svc  *Service
	mux  *http.ServeMux
	logs *bytes.Buffer
	root string // tokens
	user string
}

func newAdminTest(t *testing.T) *adminTest {
	t.Helper()
	a := &adminTest{svc: newTestService(t), mux: http.NewServeMux(), logs: new(bytes.Buffer)}
	NewHandler(a.svc, slog.New(slog.NewTextHandler(a.logs, nil))).Routes(a.mux)
	registerTestUser(t, a.svc, "root")
	registerTestUser(t, a.svc, "alice")
	testOptions(a.svc).set(closeRegistration)
	a.root = a.login(t, "root", testPassword)
	a.user = a.login(t, "alice", testPassword)
	return a
}

func (a *adminTest) login(t *testing.T, username, password string) string {
	t.Helper()
	token, _, err := a.svc.Login(t.Context(), username, password, testIP)
	if err != nil {
		t.Fatalf("login %s: %v", username, err)
	}
	return token
}

// do sends "METHOD /path body", checks the status and returns the body.
func (a *adminTest) do(t *testing.T, token, request string, wantStatus int) string {
	t.Helper()
	parts := append(strings.SplitN(request, " ", 3), "")
	req := httptest.NewRequestWithContext(t.Context(), parts[0], parts[1], strings.NewReader(parts[2]))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	a.mux.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("%s = %d %s, want %d", request, rec.Code, rec.Body, wantStatus)
	}
	return rec.Body.String()
}

func (a *adminTest) doUser(t *testing.T, request string, wantStatus int) (u adminUserResponse) {
	t.Helper()
	if err := json.Unmarshal([]byte(a.do(t, a.root, request, wantStatus)), &u); err != nil {
		t.Fatal(err)
	}
	return u
}

var adminRequests = []string{
	"GET /admin/users",
	`POST /admin/users {"username":"carol","email":"carol@example.com","password":"` + testPassword + `","role":"sudo"}`,
	`PUT /admin/users/2/role {"role":"sudo"}`,
	`PUT /admin/users/1/disabled {"disabled":true}`,
	`POST /admin/users/1/password {"password":"` + testPassword + `"}`,
	"DELETE /admin/users/1",
	"GET /admin/audit",
}

func TestAdminNeedsSudo(t *testing.T) {
	a := newAdminTest(t)
	for _, request := range adminRequests {
		a.do(t, a.user, request, 403)
		a.do(t, "unknown", request, 401)
	}
	if n, err := NewRepository(a.svc.conn, a.svc.dialect).CountUsers(t.Context(), ""); n != 2 || err != nil {
		t.Errorf("%d users, %v; want 2", n, err)
	}
}

func TestAdminCreateUser(t *testing.T) {
	a := newAdminTest(t) // with registration closed
	const body = `{"username":"%s","email":"%s","password":"%s","role":"%s"}`
	request := func(username, email, password, role string) string {
		return "POST /admin/users " + fmt.Sprintf(body, username, email, password, role)
	}
	u := a.doUser(t, request(" Carol ", "carol@example.com", testPassword, "sudo"), 201)
	if u.ID != 3 || u.Username != "carol" || u.Role != RoleSudo || u.Disabled || u.LastLoginAt != nil {
		t.Errorf("created = %+v", u)
	}
	a.do(t, a.login(t, "carol", testPassword), "GET /admin/users", 200)

	for want, requests := range map[int][]string{
		409: {
			request("alice", "new@example.com", testPassword, "user"),
			request("dave", "ALICE@example.com", testPassword, "user"),
		},
		400: {
			request("dave", "dave@example.com", testPassword, "admin"),
			request("dave", "dave@example.com", testPassword, ""),
			request("dave", "dave@example.com", "weak", "user"),
			request("d", "dave@example.com", testPassword, "user"),
		},
	} {
		for _, r := range requests {
			a.do(t, a.root, r, want)
		}
	}
	if strings.Contains(a.logs.String(), testPassword) {
		t.Error("a password was logged")
	}
}

func TestAdminListUsers(t *testing.T) {
	a := newAdminTest(t)
	repo := NewRepository(a.svc.conn, a.svc.dialect)
	createTestUser(t, repo, "under_score", RoleUser)
	createTestUser(t, repo, "underxscore", RoleUser)
	for query, want := range map[string]string{
		"":                  "4 alice root under_score underxscore",
		"?limit=1&offset=1": "4 root",
		"?q=ALI":            "1 alice",
		"?q=example.com":    "4 alice root under_score underxscore",
		"?q=r_s":            "1 under_score",
		"?q=%25":            "0",
		"?q=!":              "0",
	} {
		var list struct {
			Items []adminUserResponse `json:"items"`
			Total int                 `json:"total"`
		}
		body := a.do(t, a.root, "GET /admin/users"+query, 200)
		if err := json.Unmarshal([]byte(body), &list); err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprint(list.Total)
		for _, u := range list.Items {
			got += " " + u.Username
			if loggedIn := u.Username == "root" || u.Username == "alice"; loggedIn != (u.LastLoginAt != nil) {
				t.Errorf("%s last_login_at = %v", u.Username, u.LastLoginAt)
			}
		}
		if got != want {
			t.Errorf("list%s = %q, want %q", query, got, want)
		}
		if strings.Contains(body, "argon2") || strings.Contains(body, "hash") || list.Items == nil {
			t.Errorf("list%s = %s", query, body)
		}
	}
	a.do(t, a.root, "GET /admin/users?limit=0", 400)
}

func TestLastSudoIsProtected(t *testing.T) {
	a := newAdminTest(t)
	const demoteRoot = `PUT /admin/users/1/role {"role":"user"}`
	const demoteAlice = `PUT /admin/users/2/role {"role":"user"}`
	if body := a.do(t, a.root, demoteRoot, 409); !strings.Contains(body, "the server needs at least one active sudo") {
		t.Errorf("demote the only sudo = %s", body)
	}
	a.do(t, a.root, `PUT /admin/users/1/disabled {"disabled":true}`, 409)
	a.do(t, a.root, "DELETE /admin/users/1", 409)

	a.do(t, a.root, `PUT /admin/users/2/role {"role":"sudo"}`, 200)
	// A disabled sudo does not count, and can be demoted.
	a.do(t, a.root, `PUT /admin/users/2/disabled {"disabled":true}`, 200)
	a.do(t, a.root, demoteRoot, 409)
	a.do(t, a.root, demoteAlice, 200)
	a.do(t, a.root, `PUT /admin/users/2/role {"role":"sudo"}`, 200)
	a.do(t, a.root, `PUT /admin/users/2/disabled {"disabled":false}`, 200)

	a.do(t, a.root, demoteRoot, 200)
	a.do(t, a.root, "GET /admin/users", 403) // from the next request on
	alice := a.login(t, "alice", testPassword)
	a.do(t, alice, demoteAlice, 409)
	a.do(t, alice, "DELETE /admin/users/1", 204)
}

// Two sudos who remove each other: the check of the service has to hold even when
// the request comes from someone who is no longer an active sudo.
func TestRemovingTheLastSudoFromAnotherAccount(t *testing.T) {
	a := newAdminTest(t)
	ctx := t.Context()
	if _, err := a.svc.SetDisabled(ctx, Actor{ID: 2}, 1, true); !errors.Is(err, ErrLastSudo) {
		t.Errorf("disable = %v, want ErrLastSudo", err)
	}
	if err := a.svc.DeleteUser(ctx, Actor{ID: 2}, 1); !errors.Is(err, ErrLastSudo) {
		t.Errorf("delete = %v, want ErrLastSudo", err)
	}
	a.do(t, a.root, "GET /admin/users", 200)
}

func TestDisableUser(t *testing.T) {
	a := newAdminTest(t)
	a.do(t, a.user, "GET /auth/me", 200)
	if u := a.doUser(t, `PUT /admin/users/2/disabled {"disabled":true}`, 200); !u.Disabled {
		t.Errorf("disabled = %+v", u)
	}
	a.do(t, a.user, "GET /auth/me", 401)
	if _, _, err := a.svc.Login(t.Context(), "alice", testPassword, testIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("login while disabled = %v, want ErrInvalidCredentials", err)
	}
	// Even a session that was opened at the same moment.
	repo := NewRepository(a.svc.conn, a.svc.dialect)
	createTestSession(t, repo, 2, hashToken("late"), time.Now().UTC().Add(time.Hour))
	a.do(t, "late", "GET /auth/me", 401)

	before, err := repo.GetUserByID(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	a.do(t, a.root, `PUT /admin/users/2/disabled {"disabled":true}`, 200)
	if after, err := repo.GetUserByID(t.Context(), 2); err != nil || !after.DisabledAt.Equal(*before.DisabledAt) {
		t.Errorf("disabling twice changed the time: %v, %v", after, err)
	}

	a.do(t, a.root, "PUT /admin/users/2/disabled {}", 400)
	if u := a.doUser(t, `PUT /admin/users/2/disabled {"disabled":false}`, 200); u.Disabled {
		t.Errorf("enabled = %+v", u)
	}
	a.do(t, a.login(t, "alice", testPassword), "GET /auth/me", 200)
}

func TestResetPassword(t *testing.T) {
	a := newAdminTest(t)
	const newPassword = "another-password-2!"
	a.do(t, a.root, `POST /admin/users/2/password {"password":"weak"}`, 400)
	a.do(t, a.user, "GET /auth/me", 200)
	a.do(t, a.root, `POST /admin/users/2/password {"password":"`+newPassword+`"}`, 204)
	a.do(t, a.user, "GET /auth/me", 401)
	if _, _, err := a.svc.Login(t.Context(), "alice", testPassword, testIP); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("old password = %v, want ErrInvalidCredentials", err)
	}
	a.login(t, "alice", newPassword)
	if strings.Contains(a.logs.String(), newPassword) {
		t.Error("the password was logged")
	}
}

func TestAdminUnknownUser(t *testing.T) {
	a := newAdminTest(t)
	for _, request := range []string{
		`PUT /admin/users/9/role {"role":"user"}`,
		`PUT /admin/users/9/disabled {"disabled":true}`,
		`POST /admin/users/9/password {"password":"` + testPassword + `"}`,
		"DELETE /admin/users/9",
	} {
		a.do(t, a.root, request, 404)
	}
	a.do(t, a.root, "DELETE /admin/users/x", 400)
	a.do(t, a.root, `PUT /admin/users/2/role {"role":"Sudo"}`, 400)
}

func TestAdminActionsAreLogged(t *testing.T) {
	a := newAdminTest(t)
	a.do(t, a.root, `PUT /admin/users/2/role {"role":"sudo"}`, 200)
	a.do(t, a.root, "DELETE /admin/users/2", 204)
	a.do(t, a.root, "DELETE /admin/users/2", 404)
	for _, want := range []string{
		`level=INFO msg="admin action" role=sudo actor_id=1 action="set role" target_id=2`,
		`msg="admin action" actor_id=1 action="delete user" target_id=2`,
	} {
		if strings.Count(a.logs.String(), want) != 1 {
			t.Errorf("want one line with %s in:\n%s", want, a.logs)
		}
	}
}
