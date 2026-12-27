package installer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// testClient is a client of a server that answers every request with handler.
func testClient(t *testing.T, handler http.HandlerFunc) *client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return newClient(u.Port())
}

var testAccount = account{Username: "robert", Email: "robert@example.com", Password: "s3cret!pass"}

func TestClientRequests(t *testing.T) {
	bucket := s3{
		Kind: storageOther, Bucket: "books", Region: "eu-west-1", Endpoint: "https://s3.example.com",
		Prefix: "m/", PathStyle: true, AccessKey: "AKIA", SecretKey: "hidden",
	}
	for name, tc := range map[string]struct {
		call                       func(context.Context, *client) error
		method, path, auth, body   string
		status                     int
		answer                     string
		wantNoContentTypeAndNoBody bool
	}{
		"register": {
			call:   func(ctx context.Context, c *client) error { return c.register(ctx, testAccount, "token") },
			method: "POST", path: "/auth/register", status: 201, answer: `{"id":1}`,
			body: `{"username":"robert","email":"robert@example.com","password":"s3cret!pass","setup_token":"token"}`,
		},
		"logout": {
			call:   func(ctx context.Context, c *client) error { return c.logout(ctx, "abc") },
			method: "POST", path: "/auth/logout", auth: "Bearer abc", status: 204,
			wantNoContentTypeAndNoBody: true,
		},
		"S3": {
			call:   func(ctx context.Context, c *client) error { return c.useS3(ctx, "abc", bucket) },
			method: "PUT", path: "/settings/storage", auth: "Bearer abc", status: 200,
			answer: `{"backend_in_use":"s3"}`,
			body: `{"active_backend":"s3","s3":{"bucket":"books","region":"eu-west-1",` +
				`"endpoint":"https://s3.example.com","prefix":"m/","path_style":true}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tc.method || r.URL.Path != tc.path || r.Header.Get("Authorization") != tc.auth {
					t.Errorf("request = %s %s, authorization %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
				}
				checkBody(t, r, tc.body)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.answer)
			})
			if err := tc.call(t.Context(), c); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// checkBody compares the JSON of the request with want, which is empty for no body.
func checkBody(t *testing.T, r *http.Request, want string) {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Error(err)
		return
	}
	if want == "" {
		if len(body) != 0 || r.Header.Get("Content-Type") != "" {
			t.Errorf("body = %s, want none", body)
		}
		return
	}
	var got, wanted any
	if json.Unmarshal(body, &got) != nil || json.Unmarshal([]byte(want), &wanted) != nil ||
		!reflect.DeepEqual(got, wanted) || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("body = %s, want %s", body, want)
	}
}

func TestClientAnswers(t *testing.T) {
	setup := func(ctx context.Context, c *client) (any, error) { return c.needsSetup(ctx) }
	login := func(ctx context.Context, c *client) (any, error) { return c.login(ctx, testAccount) }
	use := func(ctx context.Context, c *client) (any, error) { return nil, c.useS3(ctx, "abc", s3{}) }
	register := func(ctx context.Context, c *client) (any, error) { return nil, c.register(ctx, testAccount, "x") }
	for name, tc := range map[string]struct {
		call   func(context.Context, *client) (any, error)
		status int
		answer string
		want   any
		err    string
	}{
		"needs setup":     {call: setup, status: 200, answer: `{"needs_setup":true}`, want: true},
		"set up":          {call: setup, status: 200, answer: `{"needs_setup":false}`, want: false},
		"no needs_setup":  {call: setup, status: 200, answer: `{}`, want: false, err: "no needs_setup"},
		"not this server": {call: setup, status: 200, answer: `<html>`, want: false, err: "could not read"},
		"too long":        {call: setup, status: 200, answer: `{"a":"` + strings.Repeat("x", maxAnswerBytes) + `"}`, want: false, err: "could not read"},
		"login":           {call: login, status: 200, answer: `{"token":"abc"}`, want: "abc"},
		"no token":        {call: login, status: 200, answer: `{}`, want: "", err: "no token"},
		"wrong password":  {call: login, status: 401, answer: `{"error":"wrong username or password"}`, want: "", err: "401: wrong username or password"},
		"no reason":       {call: register, status: 502, answer: `<html>`, err: "502: Bad Gateway"},
		"not created":     {call: register, status: 200, answer: `{}`, err: "200: OK"},
		"redirect":        {call: register, status: 307, err: "307"},
		"S3 refused":      {call: use, status: 409, answer: `{"error":"no S3 credentials"}`, err: "no S3 credentials"},
		"S3 not in use":   {call: use, status: 200, answer: `{"backend_in_use":"local","s3_error":"no bucket"}`, err: "no bucket"},
	} {
		t.Run(name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.answer)
			})
			got, err := tc.call(t.Context(), c)
			checkError(t, err, tc.err)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClientError(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"wrong setup token"}`)
	})
	err := c.register(t.Context(), testAccount, "the-token")
	var refused *apiError
	if !errors.As(err, &refused) || refused.Status != http.StatusForbidden || refused.Message != "wrong setup token" {
		t.Fatalf("error = %#v", err)
	}
}

func TestClientUnreachable(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.invalid:3128")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := newClient("1").register(ctx, testAccount, "the-token")
	checkError(t, err, "could not reach")
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), testAccount.Password) {
		t.Fatalf("error = %v", err)
	}
	if newClient("1").http.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("the client follows a proxy")
	}
	checkError(t, newClient("not a port").logout(t.Context(), "abc"), "could not make the request")
}
