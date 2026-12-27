package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	// clientTimeout is longer than the server's 10s to answer, which saving the S3
	// settings can use in full.
	clientTimeout = 30 * time.Second
	// maxAnswerBytes is far more than any answer read here.
	maxAnswerBytes = 64 << 10
)

// client talks to the server that was just started on this machine.
type client struct {
	base string
	http *http.Client
}

func newClient(port string) *client {
	return &client{
		base: "http://127.0.0.1:" + port,
		http: &http.Client{
			Timeout: clientTimeout,
			// Without a proxy: HTTP_PROXY must not get the passwords meant for this machine.
			Transport: &http.Transport{},
			// The API does not redirect, and a redirect would send the body again.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// apiError is an answer of the server that says no.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("the server answered %d: %s", e.Status, e.Message)
}

// do sends in as JSON, if not nil, and reads the answer into out, if not nil. Any
// status but want is an *apiError.
func (c *client) do(ctx context.Context, method, path, token string, in, out any, want int) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("could not encode the request: %w", err)
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return fmt.Errorf("could not make the request: %w", err)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach the server: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	answer := io.LimitReader(res.Body, maxAnswerBytes)
	if res.StatusCode != want {
		return refusal(res.StatusCode, answer)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(answer).Decode(out); err != nil {
		return fmt.Errorf("could not read the answer of %s %s: %w", method, path, err)
	}
	return nil
}

// refusal takes the reason from the body {"error": "..."}, or names the status.
func refusal(status int, body io.Reader) error {
	var answer struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(body).Decode(&answer); err != nil || answer.Error == "" {
		answer.Error = http.StatusText(status)
	}
	return &apiError{Status: status, Message: answer.Error}
}

func (c *client) needsSetup(ctx context.Context) (bool, error) {
	var answer struct {
		NeedsSetup *bool `json:"needs_setup"`
	}
	if err := c.do(ctx, http.MethodGet, "/setup", "", nil, &answer, http.StatusOK); err != nil {
		return false, err
	}
	if answer.NeedsSetup == nil {
		return false, errors.New("the answer of GET /setup has no needs_setup")
	}
	return *answer.NeedsSetup, nil
}

func (c *client) register(ctx context.Context, a account, setupToken string) error {
	in := map[string]string{
		"username": a.Username, "email": a.Email, "password": a.Password, "setup_token": setupToken,
	}
	return c.do(ctx, http.MethodPost, "/auth/register", "", in, nil, http.StatusCreated)
}

func (c *client) login(ctx context.Context, a account) (string, error) {
	in := map[string]string{"username": a.Username, "password": a.Password}
	var answer struct {
		Token string `json:"token"`
	}
	if err := c.do(ctx, http.MethodPost, "/auth/login", "", in, &answer, http.StatusOK); err != nil {
		return "", err
	}
	if answer.Token == "" {
		return "", errors.New("the answer of POST /auth/login has no token")
	}
	return answer.Token, nil
}

func (c *client) logout(ctx context.Context, token string) error {
	return c.do(ctx, http.MethodPost, "/auth/logout", token, nil, nil, http.StatusNoContent)
}

// useS3 makes object storage the storage for new files. The keys are not sent: the server has them
// from its environment.
func (c *client) useS3(ctx context.Context, token string, s s3) error {
	in := map[string]any{
		"active_backend": "s3",
		"s3": map[string]any{
			"bucket": s.Bucket, "region": s.Region, "endpoint": s.serverEndpoint(),
			"prefix": s.Prefix, "path_style": s.PathStyle,
		},
	}
	var answer struct {
		BackendInUse string `json:"backend_in_use"`
		S3Error      string `json:"s3_error"`
	}
	if err := c.do(ctx, http.MethodPut, "/settings/storage", token, in, &answer, http.StatusOK); err != nil {
		return err
	}
	if answer.BackendInUse != "s3" {
		// A refusal too: the user can answer again.
		return &apiError{Status: http.StatusOK, Message: "the server saved the settings but does not use S3: " + answer.S3Error}
	}
	return nil
}
