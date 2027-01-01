package installer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	testPassword   = "Str0ng!pass-word"
	testAccessKey  = "AKIA-TEST-ACCESS"
	testSecretKey  = "test/secret+key"
	testDBPassword = "external-db-secret"
)

// step answers one question of the fake: it changes the answers or returns an error.
type step func(*answers) error

func leave(*answers) error { return ErrCancelled }

func sameAnswers(*answers) error { return nil }

// fakeQuestions answers each question with the next step scripted for it.
type fakeQuestions struct {
	t      *testing.T
	script map[string][]step
	asked  []string // the question, and its problem
	// showConfig answers confirmShowConfig; without it, the question is unexpected.
	showConfig func() (bool, error)
}

func (f *fakeQuestions) confirmShowConfig(_ context.Context, dir string) (bool, error) {
	f.asked = append(f.asked, "show config: "+dir)
	if f.showConfig == nil {
		f.t.Errorf("unexpected question whether to show the configuration of %s", dir)
		return false, nil
	}
	return f.showConfig()
}

func (f *fakeQuestions) ask(name string, a *answers, problem string) error {
	f.t.Helper()
	f.asked = append(f.asked, strings.TrimSuffix(name+": "+problem, ": "))
	steps := f.script[name]
	if len(steps) == 0 {
		f.t.Errorf("unexpected question %q: %s", name, problem)
		return errors.New("unexpected question")
	}
	f.script[name] = steps[1:]
	return steps[0](a)
}

func (f *fakeQuestions) folder(_ context.Context, a *answers, problem string) error {
	return f.ask("folder", a, problem)
}

func (f *fakeQuestions) settings(_ context.Context, a *answers) error {
	return f.ask("settings", a, "")
}

func (f *fakeQuestions) database(_ context.Context, a *answers, problem string) error {
	return f.ask("database", a, problem)
}

func (f *fakeQuestions) account(_ context.Context, a *answers, problem string) error {
	return f.ask("account", a, problem)
}

func (f *fakeQuestions) storage(_ context.Context, a *answers, problem string) error {
	return f.ask("storage", a, problem)
}

// scriptedDocker is a runner that records the commands, and .env as it is at each up.
type scriptedDocker struct {
	dir      string
	calls    []string
	envs     []string
	upErrors []error // of the first ups; the later ones work
	errors   map[string]error
	outputs  map[string]string
	onUp     func()
	// other, if set, answers what outputs does not have, and all of show but down. Then
	// onUp and upErrors do nothing.
	other func(dir string, args []string) (string, error)
	// files, if other is not set, answers `compose config` from the files of the installation.
	files *fakeCompose
	// onStream answers stream.
	onStream func(dir string, w io.Writer, args []string) error
}

func (f *scriptedDocker) stream(ctx context.Context, dir string, w io.Writer, args ...string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	if f.onStream == nil {
		return errors.New("unexpected stream")
	}
	return f.onStream(dir, contextWriter{ctx, w}, args)
}

// contextWriter takes nothing once its context is cancelled: docker is then stopped.
type contextWriter struct {
	ctx context.Context
	w   io.Writer
}

func (c contextWriter) Write(data []byte) (int, error) {
	if c.ctx.Err() != nil {
		return 0, c.ctx.Err()
	}
	return c.w.Write(data)
}

func (f *scriptedDocker) output(ctx context.Context, dir string, args ...string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err() // docker does not even start
	}
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)
	for prefix, err := range f.errors {
		if strings.HasPrefix(call, prefix) {
			return "", err
		}
	}
	// "compose up --help" before "compose up", and so on: no prefix hides another here.
	for prefix, out := range f.outputs {
		if strings.HasPrefix(call, prefix) {
			return out, nil
		}
	}
	if f.other != nil {
		return f.other(dir, args)
	}
	if f.files != nil && args[0] == "compose" && slices.Contains(args, "config") {
		return f.files.runCompose(dir, args[1:])
	}
	return "", nil
}

func (f *scriptedDocker) show(ctx context.Context, dir string, args ...string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if strings.HasPrefix(call, "compose down") {
		return f.errors["compose down"]
	}
	if f.other != nil && !strings.HasPrefix(call, "compose up") {
		_, err := f.other(dir, args)
		return err
	}
	env, err := os.ReadFile(filepath.Join(f.dir, envFile))
	if err != nil {
		return err
	}
	f.envs = append(f.envs, string(env))
	if f.other != nil {
		_, err := f.other(dir, args)
		return err
	}
	if f.onUp != nil {
		f.onUp()
	}
	if len(f.upErrors) == 0 {
		return nil
	}
	err, f.upErrors = f.upErrors[0], f.upErrors[1:]
	return err
}

func (f *scriptedDocker) count(prefix string) (n int) {
	for _, call := range f.calls {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

type reply struct {
	status  int
	message string
}

// fakeServer answers like the API of the server. Each route takes its replies in turn,
// and succeeds once there are none.
type fakeServer struct {
	needsSetup bool
	replies    map[string][]reply
	requests   []string
	bodies     []map[string]any
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route := r.Method + " " + r.URL.Path
	f.requests = append(f.requests, route)
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body) // a GET has none
	f.bodies = append(f.bodies, body)
	if replies := f.replies[route]; len(replies) > 0 {
		f.replies[route] = replies[1:]
		w.WriteHeader(replies[0].status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": replies[0].message})
		return
	}
	switch route {
	case "GET /setup":
		_ = json.NewEncoder(w).Encode(map[string]bool{"needs_setup": f.needsSetup})
	case "POST /auth/register":
		w.WriteHeader(http.StatusCreated)
	case "POST /auth/login":
		_, _ = io.WriteString(w, `{"token":"session-token"}`)
	case "POST /auth/logout":
		w.WriteHeader(http.StatusNoContent)
	case "PUT /settings/storage":
		_, _ = io.WriteString(w, `{"backend_in_use":"s3"}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeServer) count(route string) (n int) {
	for _, r := range f.requests {
		if r == route {
			n++
		}
	}
	return n
}

// bench is an installer with a fake user, docker and server.
type bench struct {
	in      *installer
	ask     *fakeQuestions
	docker  *scriptedDocker
	server  *fakeServer
	out     *bytes.Buffer
	dir     string
	answers answers // what the settings question gives
}

func newBench(t *testing.T) *bench {
	t.Helper()
	b := &bench{
		ask:    &fakeQuestions{t: t, script: map[string][]step{}},
		server: &fakeServer{needsSetup: true, replies: map[string][]reply{}},
		out:    &bytes.Buffer{},
		dir:    filepath.Join(t.TempDir(), "museion"),
	}
	srv := httptest.NewServer(b.server)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	b.docker = &scriptedDocker{
		dir:    b.dir,
		files:  &fakeCompose{},
		errors: map[string]error{},
		outputs: map[string]string{
			"compose up --help": "--wait-timeout",
			"compose ls":        "[]",
			"info":              `["name=seccomp"]`,
			"compose ps":        "abc123\n",
			"inspect":           "172.20.0.1 \n",
			"compose logs":      "db | could not start",
		},
	}
	b.answers = answers{
		Dir:     b.dir,
		DB:      database{Driver: driverPostgres},
		Port:    u.Port(),
		Account: account{Username: "admin", Email: "admin@example.com", Password: testPassword},
	}
	b.ask.script["folder"] = []step{func(a *answers) error { a.Dir = b.dir; return nil }}
	b.ask.script["settings"] = []step{func(a *answers) error { *a = b.answers; return nil }}
	compose := fstest.MapFS{}
	for _, name := range []string{composeFile, postgresFile, mysqlFile, rustfsFile} {
		compose[name] = &fstest.MapFile{Data: []byte("services: {}\n")}
	}
	b.in = &installer{
		opts:      Options{Version: "1.2.3", Compose: compose, Out: b.out},
		ask:       b.ask,
		runner:    b.docker,
		out:       newPrinter(b.out),
		newClient: newClient,
		uid:       1000,
		gid:       1001,
		// The port is that of the fake server.
		portFree: func(string) error { return nil },
	}
	return b
}

func (b *bench) withS3() {
	b.answers.S3 = s3{Kind: storageAmazon, Bucket: "books", Region: "eu-west-1", AccessKey: testAccessKey, SecretKey: testSecretKey}
}

// existing makes the folder hold an installation.
func (b *bench) existing(t *testing.T) {
	t.Helper()
	g := generated{Version: "1.2.3", SetupToken: "SETUPTOKEN234567", DBPassword: "DBPASSWORD234567"}
	if err := writeFiles(b.in.opts.Compose, b.answers, g); err != nil {
		t.Fatal(err)
	}
}

func (b *bench) env(t *testing.T, key string) string {
	t.Helper()
	value, err := readEnv(b.dir, key)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

// wants fails unless docker ran command and the server got route that many times.
func (b *bench) wants(t *testing.T, command string, runs int, route string, requests int) {
	t.Helper()
	if got := b.docker.count(command); got != runs {
		t.Errorf("%d times %q, want %d; docker %v", got, command, runs, b.docker.calls)
	}
	if got := b.server.count(route); got != requests {
		t.Errorf("%d times %q, want %d; requests %v", got, route, requests, b.server.requests)
	}
}

// noSecrets fails if the output or err has a secret.
func (b *bench) noSecrets(t *testing.T, err error) {
	t.Helper()
	text := b.out.String()
	if err != nil {
		text += err.Error()
	}
	secrets := []string{testPassword, testAccessKey, testSecretKey, testDBPassword, "session-token"}
	for _, env := range b.docker.envs {
		for line := range strings.Lines(env) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
			if value != "" && slices.Contains([]string{"SETUP_TOKEN", "DB_PASSWORD", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"}, key) {
				secrets = append(secrets, value)
			}
		}
	}
	// Nor may one be an argument of docker, which every process can see.
	text += strings.Join(b.docker.calls, "\n")
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Errorf("the output has the secret %q:\n%s", secret, text)
		}
	}
}

func (b *bench) run(t *testing.T) error {
	t.Helper()
	err := b.in.run(t.Context())
	b.noSecrets(t, err)
	return err
}

func TestNewInstallation(t *testing.T) {
	b := newBench(t)
	b.withS3()
	b.answers.Proxy = true
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /setup", "POST /auth/register", "POST /auth/login", "PUT /settings/storage", "POST /auth/logout"}
	if !slices.Equal(b.server.requests, want) {
		t.Errorf("requests %v, want %v", b.server.requests, want)
	}
	if got := b.server.bodies[1]["setup_token"]; got == "" || got != b.env(t, "SETUP_TOKEN") {
		t.Errorf("registered with the token %q, not that of .env", got)
	}
	if got := b.env(t, "TRUSTED_PROXIES"); got != "172.20.0.1/32" {
		t.Errorf("TRUSTED_PROXIES=%s", got)
	}
	if got := b.env(t, proxyKey); got != "172.20.0.1/32" {
		t.Errorf("%s=%s", proxyKey, got)
	}
	// Once to start, once for the proxy; the keys were there from the start.
	if ups, downs := b.docker.count("compose up -d"), b.docker.count("compose down"); ups != 2 || downs != 0 {
		t.Errorf("%d ups and %d downs, want 2 and 0", ups, downs)
	}
}

func TestProxyIPv6(t *testing.T) {
	b := newBench(t)
	b.answers.Proxy = true
	b.docker.outputs["inspect"] = "fd00::1 "
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	if got := strings.Trim(b.env(t, "TRUSTED_PROXIES"), `"`); got != "fd00::1/128" {
		t.Errorf("TRUSTED_PROXIES=%s", got)
	}
}

func TestContainerUser(t *testing.T) {
	tests := []struct {
		name, dataDir, security string
		uid                     int
		want                    string
	}{
		{name: "volume", security: "[]", uid: 1000},
		{name: "rootless", dataDir: "/srv/books", security: `["name=rootless"]`, uid: 1000, want: "0:0"},
		{name: "root", dataDir: "/srv/books", security: "[]", uid: 0},
		{name: "another user", dataDir: "/srv/books", security: "[]", uid: 1000, want: "1000:1001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBench(t)
			b.in.uid = tt.uid
			b.docker.outputs["info"] = tt.security
			got, err := b.in.containerUser(t.Context(), docker{run: b.docker}, tt.dataDir)
			if err != nil || got != tt.want {
				t.Errorf("containerUser = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

// envValue is the value of key in the text of a .env.
func envValue(env, key string) string {
	_, after, _ := strings.Cut(env, "\n"+key+"=")
	value, _, _ := strings.Cut(after, "\n")
	return value
}

func TestDatabaseFailsThenWorks(t *testing.T) {
	b := newBench(t)
	b.docker.upErrors = []error{errors.New("unhealthy")}
	b.ask.script["database"] = []step{func(a *answers) error {
		a.DB = database{Driver: driverMySQL}
		return nil
	}}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	if ups, downs := b.docker.count("compose up -d"), b.docker.count("compose down"); ups != 2 || downs != 1 {
		t.Errorf("%d ups and %d downs, want 2 and 1", ups, downs)
	}
	if !strings.Contains(b.out.String(), "could not start") {
		t.Errorf("the logs are not shown:\n%s", b.out)
	}
	for _, key := range []string{"SETUP_TOKEN", "DB_PASSWORD"} {
		first, second := envValue(b.docker.envs[0], key), envValue(b.docker.envs[1], key)
		if first == "" || first != second {
			t.Errorf("%s changed between the tries", key)
		}
	}
	if !strings.Contains(b.docker.envs[1], mysqlFile) {
		t.Errorf("the second try does not use MySQL:\n%s", b.docker.envs[1])
	}
}

func TestExternalDatabaseProblem(t *testing.T) {
	b := newBench(t)
	b.answers.DB = database{
		Driver: driverPostgres, External: true,
		Host: "localhost", Port: "5432", Name: "museion", User: "museion", Password: testDBPassword,
	}
	b.docker.upErrors = []error{errors.New("unhealthy")}
	b.ask.script["database"] = []step{sameAnswers}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	if got := b.ask.asked[len(b.ask.asked)-1]; !strings.Contains(got, "not only on 127.0.0.1") {
		t.Errorf("asked %q", got)
	}
}

// Without logs no container ran: the database is not the reason, and is not asked again.
func TestNoContainerStarted(t *testing.T) {
	b := newBench(t)
	b.docker.outputs["compose logs"] = ""
	b.docker.upErrors = []error{errors.New("pull access denied")}
	err := b.run(t)
	for _, want := range []string{"could not be downloaded", "pull access denied", "run the installer again"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("run = %v, want %q", err, want)
		}
	}
	b.wants(t, "compose down", 1, "GET /setup", 0)

	// The hint is true: the next run tries the same files again.
	b.ask.script["folder"] = []step{func(a *answers) error { a.Dir = b.dir; return nil }}
	b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
	b.ask.script["storage"] = []step{sameAnswers}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	b.wants(t, "compose up -d", 2, "POST /auth/register", 1)
}

func TestDatabaseWithAccounts(t *testing.T) {
	tests := []struct {
		name       string
		s3         bool
		want, lack string // in the output
	}{
		{name: "local storage", want: "already has accounts", lack: "needs a sign-in"},
		{name: "S3", s3: true, want: "needs a sign-in", lack: "Sign in as"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBench(t)
			b.server.needsSetup = false
			if tt.s3 {
				b.withS3()
			}
			if err := b.run(t); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(b.server.requests, []string{"GET /setup"}) {
				t.Errorf("requests %v", b.server.requests)
			}
			out := b.out.String()
			if !strings.Contains(out, tt.want) || strings.Contains(out, tt.lack) || strings.Contains(out, "Sign in as") {
				t.Errorf("want %q and not %q:\n%s", tt.want, tt.lack, out)
			}
		})
	}
}

// cancelCase is one place where the user leaves.
type cancelCase struct {
	name    string
	prepare func(t *testing.T, b *bench, cancel context.CancelFunc)
	hint    string // part of what the error says, or empty for nothing to go on with
	downs   int
}

func cancelCases() []cancelCase {
	refuse := func(b *bench, route string) {
		b.server.replies[route] = []reply{{http.StatusBadRequest, "refused"}}
	}
	return []cancelCase{
		{name: "folder", prepare: func(_ *testing.T, b *bench, _ context.CancelFunc) {
			b.ask.script["folder"] = []step{leave}
		}},
		{name: "settings", prepare: func(_ *testing.T, b *bench, _ context.CancelFunc) {
			b.ask.script["settings"] = []step{leave}
		}},
		{name: "database", hint: "did not work", downs: 1, prepare: func(_ *testing.T, b *bench, _ context.CancelFunc) {
			b.docker.upErrors = []error{errors.New("unhealthy")}
			b.ask.script["database"] = []step{leave}
		}},
		{name: "during up", hint: "to go on", prepare: func(_ *testing.T, b *bench, cancel context.CancelFunc) {
			b.docker.onUp = cancel
			b.docker.upErrors = []error{context.Canceled}
		}},
		{name: "account", hint: "to go on", prepare: func(_ *testing.T, b *bench, _ context.CancelFunc) {
			refuse(b, "POST /auth/register")
			b.ask.script["account"] = []step{leave}
		}},
		{name: "storage", hint: "does not ask about the object storage again", prepare: func(_ *testing.T, b *bench, _ context.CancelFunc) {
			b.withS3()
			refuse(b, "PUT /settings/storage")
			b.ask.script["storage"] = []step{leave}
		}},
		{name: "continued, account", hint: "to go on", prepare: func(t *testing.T, b *bench, _ context.CancelFunc) {
			b.existing(t)
			b.ask.script["account"] = []step{leave}
		}},
		{name: "continued, storage", hint: "does not ask about the object storage again", prepare: func(t *testing.T, b *bench, _ context.CancelFunc) {
			b.existing(t)
			b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
			b.ask.script["storage"] = []step{leave}
		}},
	}
}

func TestCancel(t *testing.T) {
	for _, tt := range cancelCases() {
		t.Run(tt.name, func(t *testing.T) {
			b := newBench(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			tt.prepare(t, b, cancel)
			err := b.in.run(ctx)
			b.noSecrets(t, err)
			if !errors.Is(err, ErrCancelled) {
				t.Fatalf("run = %v, want ErrCancelled", err)
			}
			if got := err.Error(); tt.hint == "" && got != ErrCancelled.Error() || !strings.Contains(got, tt.hint) {
				t.Errorf("run = %q, want the hint %q", got, tt.hint)
			}
			if got := b.docker.count("compose down"); got != tt.downs {
				t.Errorf("%d downs, want %d", got, tt.downs)
			}
			if login, logout := b.server.count("POST /auth/login"), b.server.count("POST /auth/logout"); login != logout {
				t.Errorf("%d logins and %d logouts", login, logout)
			}
		})
	}
}

// After Ctrl-C the session must still be ended.
func TestLogoutAfterCancel(t *testing.T) {
	b := newBench(t)
	b.withS3()
	b.server.replies["PUT /settings/storage"] = []reply{{http.StatusBadRequest, "refused"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b.ask.script["storage"] = []step{func(*answers) error { cancel(); return ErrCancelled }}
	if err := b.in.run(ctx); !errors.Is(err, ErrCancelled) {
		t.Fatalf("run = %v", err)
	}
	if b.server.count("POST /auth/logout") != 1 {
		t.Errorf("requests %v, want a logout", b.server.requests)
	}
}

func TestAccountRefused(t *testing.T) {
	b := newBench(t)
	b.server.replies["POST /auth/register"] = []reply{
		{http.StatusBadRequest, "password is too weak"},
		{http.StatusConflict, "username or email already taken"},
	}
	b.ask.script["account"] = []step{sameAnswers, func(a *answers) error { a.Account.Username = "other"; return nil }}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	want := []string{"folder", "settings", "account: password is too weak", "account: username or email already taken"}
	if !slices.Equal(b.ask.asked, want) {
		t.Errorf("asked %q, want %q", b.ask.asked, want)
	}
	if got := b.server.bodies[3]["username"]; got != "other" {
		t.Errorf("registered %v, want the new name", got)
	}
}

func TestS3Refused(t *testing.T) {
	const newKey = "another-secret-key"
	right := func(a *answers) error { a.S3.Bucket = "right"; return nil }
	off := func(a *answers) error { a.S3 = s3{}; return nil }
	tests := []struct {
		name   string
		status int
		noKeys bool
		again  step
		ups    int
		tries  int    // PUT /settings/storage
		secret string // AWS_SECRET_ACCESS_KEY at the end
		done   string // part of the output
	}{
		{name: "accepted", again: right, ups: 1, tries: 2, secret: testSecretKey},
		{name: "saved but not used", status: http.StatusOK, again: right, ups: 1, tries: 2, secret: testSecretKey},
		{name: "new keys", again: func(a *answers) error { a.S3.SecretKey = newKey; return nil }, ups: 2, tries: 2, secret: newKey},
		{name: "switched off", again: off, ups: 2, tries: 1, done: "no such bucket"},
		{name: "switched off without keys", noKeys: true, again: off, ups: 2, tries: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBench(t)
			b.withS3()
			if tt.noKeys {
				b.answers.S3.AccessKey, b.answers.S3.SecretKey = "", ""
			}
			status := cmp.Or(tt.status, http.StatusBadRequest)
			b.server.replies["PUT /settings/storage"] = []reply{{status, "no such bucket"}}
			b.ask.script["storage"] = []step{tt.again}
			if err := b.run(t); err != nil {
				t.Fatal(err)
			}
			b.wants(t, "compose up -d", tt.ups, "PUT /settings/storage", tt.tries)
			b.wants(t, "compose down", 0, "POST /auth/logout", 1)
			if got := strings.Trim(b.env(t, "AWS_SECRET_ACCESS_KEY"), `"`); got != tt.secret {
				t.Errorf("the secret key in .env is %q, want %q", got, tt.secret)
			}
			if !strings.Contains(b.out.String(), tt.done) {
				t.Errorf("the output does not say %q:\n%s", tt.done, b.out)
			}
		})
	}
}

type continueCase struct {
	name     string
	prepare  func(t *testing.T, b *bench)
	requests []string
	ups      int
	trusted  string
}

func continueCases() []continueCase {
	account := func(b *bench) {
		b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
	}
	proxy := func(marker, trusted string) func(*testing.T, *bench) {
		return func(t *testing.T, b *bench) {
			b.server.needsSetup = false
			if err := setEnv(b.dir, map[string]string{proxyKey: marker, "TRUSTED_PROXIES": trusted}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return []continueCase{
		{name: "with an account", ups: 1, requests: []string{"GET /setup"}, prepare: func(_ *testing.T, b *bench) {
			b.server.needsSetup = false
		}},
		{
			name: "without an account", ups: 1, requests: []string{"GET /setup", "POST /auth/register"},
			prepare: func(_ *testing.T, b *bench) {
				account(b)
				b.ask.script["storage"] = []step{sameAnswers}
			},
		},
		{
			name: "without an account, with S3", ups: 2,
			requests: []string{"GET /setup", "POST /auth/register", "POST /auth/login", "PUT /settings/storage", "POST /auth/logout"},
			prepare: func(_ *testing.T, b *bench) {
				account(b)
				b.ask.script["storage"] = []step{func(a *answers) error {
					a.S3 = s3{Kind: storageAmazon, Bucket: "books", AccessKey: testAccessKey, SecretKey: testSecretKey}
					return nil
				}}
			},
		},
		{
			name: "proxy not set up yet", ups: 2, trusted: "172.20.0.1/32", requests: []string{"GET /setup"},
			prepare: proxy(proxyPending, ""),
		},
		{
			name: "same gateway", ups: 1, trusted: "172.20.0.1/32", requests: []string{"GET /setup"},
			prepare: proxy("172.20.0.1/32", "172.20.0.1/32"),
		},
		{
			name: "another gateway", ups: 2, trusted: "172.20.0.1/32", requests: []string{"GET /setup"},
			prepare: proxy("172.19.0.1/32", "172.19.0.1/32"),
		},
		{
			name: "proxies written by hand", ups: 1, trusted: "10.0.0.0/8", requests: []string{"GET /setup"},
			prepare: proxy("172.19.0.1/32", "10.0.0.0/8"),
		},
	}
}

func TestContinue(t *testing.T) {
	for _, tt := range continueCases() {
		t.Run(tt.name, func(t *testing.T) {
			b := newBench(t)
			b.existing(t)
			tt.prepare(t, b)
			if err := b.run(t); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(b.server.requests, tt.requests) {
				t.Errorf("requests %v, want %v", b.server.requests, tt.requests)
			}
			b.wants(t, "compose up -d", tt.ups, "POST /auth/login", strings.Count(strings.Join(tt.requests, " "), "/auth/login"))
			b.wants(t, "compose down", 0, "GET /setup", 1)
			if got := b.env(t, "TRUSTED_PROXIES"); got != tt.trusted {
				t.Errorf("TRUSTED_PROXIES=%q, want %q", got, tt.trusted)
			}
			// The keys must be in .env before the server is asked to use them.
			if slices.Contains(tt.requests, "PUT /settings/storage") && b.env(t, "AWS_ACCESS_KEY_ID") != testAccessKey {
				t.Error("the keys are not in .env")
			}
		})
	}
}

// An installation is not updated by the way: only update makes a backup first.
func TestInstallPointsToUpdate(t *testing.T) {
	for _, versions := range [][2]string{{"1.2.3", "1.3.0"}, {"1.9.0", "1.10.0"}, {"1.3.0-rc.1", "1.3.0"}} {
		from, to := versions[0], versions[1]
		t.Run(from+" to "+to, func(t *testing.T) {
			b := newUpdateBench(t, from, to)
			b.server.needsSetup = false
			before := b.files(t)
			wantsPointer(t, b.run(t), b.dir, from, to)
			b.wantsUntouched(t, before)
			if len(b.server.requests) > 0 {
				t.Errorf("asked the server %q", b.server.requests)
			}
		})
	}
}

// wantsPointer fails unless err says that the folder dir has the version from, and that museion
// update brings it to version to.
func wantsPointer(t *testing.T, err error, dir, from, to string) {
	t.Helper()
	if err == nil || errors.Is(err, ErrCancelled) {
		t.Errorf("run = %v, want that it points to update", err)
		return
	}
	for _, want := range []string{dir, from, to, "museion update"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("run = %q, want %q in it", err, want)
		}
	}
	// The hint for what the installer can go on with.
	if strings.Contains(err.Error(), "run the installer again") {
		t.Errorf("run = %q, and the installer would only say the same again", err)
	}
}

func TestInstallResumesWhenNotOlder(t *testing.T) {
	for _, versions := range [][2]string{
		{"1.3.0", "1.3.0"},
		{"1.4.0", "1.3.0"},
		{"1.3.0", "1.3.0-rc.1"},
		// One that is not exact says nothing about which is older.
		{"latest", "1.3.0"},
		{"edge", "1.3.0"},
		{"1.2", "1.3.0"},
		{"", "1.3.0"},
		{"1.2.3", "edge"},
	} {
		from, to := versions[0], versions[1]
		b := newBench(t)
		b.existing(t)
		b.server.needsSetup = false
		b.in.opts.Version = to
		if err := setEnv(b.dir, map[string]string{"MUSEION_VERSION": from}); err != nil {
			t.Fatal(err)
		}
		if err := b.run(t); err != nil {
			t.Errorf("version %q with the installer of %q: run = %v, want that it continues", from, to, err)
		}
		b.wants(t, "compose up -d", 1, "GET /setup", 1)
		if got := b.env(t, "MUSEION_VERSION"); got != from {
			t.Errorf("version %q with the installer of %q: .env has now %q", from, to, got)
		}
	}
}

type failureCase struct {
	name    string
	prepare func(t *testing.T, b *bench)
	want    string // part of the error
	downs   int
}

func newFailureCases() []failureCase {
	boom := errors.New("boom")
	answer := func(route string, status int) func(*testing.T, *bench) {
		return func(_ *testing.T, b *bench) {
			b.withS3()
			b.server.replies[route] = []reply{{status, "boom"}}
		}
	}
	return []failureCase{
		{name: "no docker", want: "boom", prepare: func(_ *testing.T, b *bench) { b.docker.errors["version"] = boom }},
		{name: "name taken", want: "boom", prepare: func(_ *testing.T, b *bench) { b.docker.errors["compose ls"] = boom }},
		{name: "rootless unknown", want: "boom", prepare: func(_ *testing.T, b *bench) {
			b.answers.DataDir = filepath.Join(b.dir, "data")
			b.docker.errors["info"] = boom
		}},
		{name: "no compose files", want: "could not write the files", prepare: func(_ *testing.T, b *bench) {
			b.in.opts.Compose = fstest.MapFS{}
		}},
		{name: "down fails", want: "could not remove", downs: 1, prepare: func(_ *testing.T, b *bench) {
			b.docker.upErrors = []error{boom}
			b.docker.errors["compose down"] = boom
		}},
		{name: "no gateway", want: "proxy", prepare: func(_ *testing.T, b *bench) {
			b.answers.Proxy = true
			b.docker.errors["inspect"] = boom
		}},
		{name: "bad gateway", want: "proxy", prepare: func(_ *testing.T, b *bench) {
			b.answers.Proxy = true
			b.docker.outputs["inspect"] = ""
		}},
		{name: "proxy restart", want: "did not start again", prepare: func(_ *testing.T, b *bench) {
			b.answers.Proxy = true
			b.docker.upErrors = []error{nil, boom}
		}},
		{name: "register", want: "could not make the account", prepare: answer("POST /auth/register", http.StatusForbidden)},
		{name: "server gone", want: "whether it has an account", prepare: func(_ *testing.T, b *bench) {
			b.answers.Port = "1"
		}},
		{name: "login", want: "could not log in", prepare: answer("POST /auth/login", http.StatusServiceUnavailable)},
	}
}

func continuedFailureCases() []failureCase {
	return []failureCase{
		{name: "unreadable .env", want: "look for an installation", prepare: func(t *testing.T, b *bench) {
			if err := os.MkdirAll(filepath.Join(b.dir, envFile), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "continued, does not start", want: "did not start", prepare: func(t *testing.T, b *bench) {
			b.existing(t)
			b.docker.upErrors = []error{errors.New("boom")}
		}},
		{name: "continued, no answer", want: "whether it has an account", prepare: func(t *testing.T, b *bench) {
			b.existing(t)
			b.server.replies["GET /setup"] = []reply{{http.StatusInternalServerError, "boom"}}
		}},
	}
}

func TestFailures(t *testing.T) {
	for _, tt := range append(newFailureCases(), continuedFailureCases()...) {
		t.Run(tt.name, func(t *testing.T) {
			b := newBench(t)
			tt.prepare(t, b)
			err := b.run(t)
			if err == nil || errors.Is(err, ErrCancelled) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("run = %v, want an error with %q", err, tt.want)
			}
			if got := b.docker.count("compose down"); got != tt.downs {
				t.Errorf("%d downs, want %d", got, tt.downs)
			}
		})
	}
}

// Run itself, with the real user interface, which does not ask after Ctrl-C.
func TestRunCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := Run(ctx, Options{Version: "1.2.3", Out: &out}); !errors.Is(err, ErrCancelled) {
		t.Errorf("Run = %v, want ErrCancelled", err)
	}
}

// composeLS is what `compose ls` answers for a project made from the files.
func composeLS(t *testing.T, name string, files ...string) string {
	t.Helper()
	data, err := json.Marshal([]map[string]string{{"Name": name, "ConfigFiles": strings.Join(files, ",")}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type projectCase struct {
	name string
	// file is the compose file that docker knows the project by.
	file    func(t *testing.T, b *bench) string
	refused bool
}

func projectCases() []projectCase {
	other := func(folder string) func(*testing.T, *bench) string {
		return func(t *testing.T, _ *bench) string {
			t.Helper()
			file := filepath.Join(t.TempDir(), folder, composeFile)
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return file
		}
	}
	return []projectCase{
		{name: "another folder", file: other("museion"), refused: true},
		{name: "another folder with a comma", file: other("a,b"), refused: true},
		{name: "another folder without compose.yaml", file: func(t *testing.T, b *bench) string {
			t.Helper()
			file := other("museion")(t, b)
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			return file
		}, refused: true},
		{name: "this folder", file: func(_ *testing.T, b *bench) string { return filepath.Join(b.dir, composeFile) }},
		{name: "a link to this folder", file: func(t *testing.T, b *bench) string {
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(b.dir, link); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(link, composeFile)
		}},
		{name: "renamed folder", file: func(t *testing.T, _ *bench) string {
			return filepath.Join(t.TempDir(), "gone", composeFile)
		}},
	}
}

// `up` would recreate the containers of another installation on its volumes.
func TestContinueProjectOfAnotherFolder(t *testing.T) {
	for _, tt := range projectCases() {
		t.Run(tt.name, func(t *testing.T) {
			b := newBench(t)
			b.existing(t)
			b.server.needsSetup = false
			file := tt.file(t, b)
			b.docker.outputs["compose ls"] = composeLS(t, "museion", file, filepath.Join(filepath.Dir(file), postgresFile))
			err := b.run(t)
			if !tt.refused {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), filepath.Dir(file)) || strings.Contains(err.Error(), "--volumes") {
				t.Errorf("run = %v, want an error that names the other folder", err)
			}
			b.wants(t, "compose up -d", 0, "GET /setup", 0)
			b.wants(t, "compose down", 0, "GET /setup", 0)
		})
	}
}

// The name in .env counts, not that of the folder: it may have been renamed.
func TestContinueUsesProjectNameOfEnv(t *testing.T) {
	b := newBench(t)
	b.existing(t)
	if err := setEnv(b.dir, map[string]string{"COMPOSE_PROJECT_NAME": "before"}); err != nil {
		t.Fatal(err)
	}
	b.docker.outputs["compose ls"] = composeLS(t, "before", filepath.Join(b.answers.Dir, "..", composeFile))
	if err := os.WriteFile(filepath.Join(b.dir, "..", composeFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.run(t); err == nil || !strings.Contains(err.Error(), `"before"`) {
		t.Errorf("run = %v, want a refusal", err)
	}
}

// Compose also reads a name that was written by hand, and `up` would go by it.
func TestContinueRefusesProjectWrittenByHand(t *testing.T) {
	for _, line := range byHandLines("COMPOSE_PROJECT_NAME", "before") {
		t.Run(line, func(t *testing.T) {
			b := newBench(t)
			b.existing(t)
			b.server.needsSetup = false
			b.setEnv(t, "COMPOSE_PROJECT_NAME", "museion")
			b.addToEnv(t, line)
			b.docker.outputs["compose ls"] = composeLS(t, "before", projectCases()[0].file(t, b))
			if err := b.run(t); err == nil || !strings.Contains(err.Error(), `"before"`) {
				t.Errorf("run = %v, want a refusal", err)
			}
			b.wants(t, "compose up -d", 0, "GET /setup", 0)
		})
	}
}

// A folder whose name docker already uses is asked for again, and nothing is made in it.
func TestNameTakenAsksForAnotherFolder(t *testing.T) {
	b := newBench(t)
	taken := filepath.Join(t.TempDir(), "taken")
	b.docker.outputs["compose ls"] = composeLS(t, "taken", filepath.Join(taken, composeFile))
	b.ask.script["folder"] = []step{
		func(a *answers) error { a.Dir = taken; return nil },
		func(a *answers) error { a.Dir = b.dir; return nil },
	}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	if len(b.ask.asked) < 3 || b.ask.asked[0] != "folder" || b.ask.asked[2] != "settings" ||
		!strings.Contains(b.ask.asked[1], `"taken"; pick another folder name`) {
		t.Errorf("asked %q", b.ask.asked)
	}
	if _, err := os.Stat(taken); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused folder: %v", err)
	}
	b.wants(t, "compose up -d", 1, "POST /auth/register", 1)
}

func TestPortTakenWhenStarting(t *testing.T) {
	for _, logs := range []string{"server | port is already allocated", ""} {
		b := newBench(t)
		b.docker.outputs["compose logs"] = logs
		b.docker.upErrors = []error{errors.New("unhealthy")}
		b.in.portFree = func(string) error { return errors.New("another program uses this port") }
		err := b.run(t)
		for _, want := range []string{"another program uses this port", "MUSEION_PORT", "run the installer again"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("logs %q: run = %v, want %q", logs, err, want)
			}
		}
		b.wants(t, "compose down", 1, "GET /setup", 0)
	}
}

func TestS3Marker(t *testing.T) {
	refused := []reply{{http.StatusBadRequest, "no such bucket"}}
	tests := []struct {
		name  string
		again step // the answer after a refusal, or nil for none
		want  string
	}{
		{name: "used", want: s3Done},
		{name: "switched off", again: func(a *answers) error { a.S3 = s3{}; return nil }, want: s3Done},
		{name: "left", again: leave, want: s3Pending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBench(t)
			b.withS3()
			if tt.again != nil {
				b.server.replies["PUT /settings/storage"] = refused
				b.ask.script["storage"] = []step{tt.again}
			}
			err := b.run(t)
			if got := b.env(t, s3Key); got != tt.want {
				t.Errorf("%s=%s, want %s (%v)", s3Key, got, tt.want, err)
			}
		})
	}
}

// An interrupted installation must not forget that S3 was chosen.
func TestContinueWithS3Pending(t *testing.T) {
	b := newBench(t)
	b.withS3()
	b.existing(t)
	b.server.needsSetup = false
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"did not finish", s3ByHand} {
		if !strings.Contains(b.out.String(), want) {
			t.Errorf("the output does not say %q:\n%s", want, b.out)
		}
	}
}

func TestContinueWithoutAccountMarksS3(t *testing.T) {
	for want, choice := range map[string]bool{s3Done: false, s3Pending: true} {
		b := newBench(t)
		b.withS3()
		b.existing(t)
		b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
		b.ask.script["storage"] = []step{func(a *answers) error {
			a.S3 = s3{}
			if choice {
				a.S3 = b.answers.S3
				b.server.replies["POST /auth/login"] = []reply{{http.StatusServiceUnavailable, "busy"}}
			}
			return nil
		}}
		err := b.run(t)
		if got := b.env(t, s3Key); got != want {
			t.Errorf("S3 chosen %v: %s=%s, want %s (%v)", choice, s3Key, got, want, err)
		}
	}
}

func TestDatabaseProblem(t *testing.T) {
	for host, rootless := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "db.example.com": false} {
		got := databaseProblem(database{Driver: driverPostgres, External: true, Host: host})
		if strings.Contains(got, "rootless") != rootless {
			t.Errorf("%s: %q", host, got)
		}
	}
}

// generatedRustFS is what the storage question gives for the RustFS next to the server.
func generatedRustFS(a *answers) error {
	a.S3 = newS3(storageRustFS)
	a.S3.AccessKey, a.S3.SecretKey = testAccessKey, testSecretKey
	return nil
}

// storageBodies are the s3 objects of the PUT /settings/storage requests.
func (b *bench) storageBodies() (all []map[string]any) {
	for i, r := range b.server.requests {
		if r == "PUT /settings/storage" {
			s, _ := b.server.bodies[i]["s3"].(map[string]any)
			all = append(all, s)
		}
	}
	return all
}

// From RustFS in compose, after a refusal, to a service on this machine, after another
// one back to RustFS.
func TestStorageChangesAfterRefusals(t *testing.T) {
	b := newBench(t)
	if err := generatedRustFS(&b.answers); err != nil {
		t.Fatal(err)
	}
	b.server.replies["PUT /settings/storage"] = []reply{
		{http.StatusBadRequest, "RustFS says no to " + testAccessKey},
		{http.StatusBadRequest, "dial http://host.docker.internal:9000: host.docker.internal refused other-secret-key"},
	}
	b.ask.script["storage"] = []step{
		func(a *answers) error {
			a.S3 = s3{
				Kind: storageOwnRustFS, Bucket: "books", Endpoint: "http://localhost:9000", PathStyle: true,
				AccessKey: testAccessKey, SecretKey: "other-secret-key",
			}
			return nil
		},
		generatedRustFS,
	}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	var endpoints []string
	for _, body := range b.storageBodies() {
		endpoint, _ := body["endpoint"].(string)
		endpoints = append(endpoints, endpoint)
	}
	want := []string{"http://rustfs:9000", "http://host.docker.internal:9000", "http://rustfs:9000"}
	if !slices.Equal(endpoints, want) {
		t.Errorf("endpoints %v, want %v", endpoints, want)
	}
	// Once to start, and once for each change of the files.
	if got := len(b.docker.envs); got != 3 {
		t.Fatalf("%d ups, want 3", got)
	}
	for i, rustfs := range []bool{true, false, true} {
		if got := strings.Contains(envValue(b.docker.envs[i], "COMPOSE_FILE"), rustfsFile); got != rustfs {
			t.Errorf("up %d: RustFS in the files = %v", i, got)
		}
	}
	if got := b.docker.count("compose up -d --wait --wait-timeout 300 --remove-orphans"); got != 2 {
		t.Errorf("%d ups remove orphans, want 2: %v", got, b.docker.calls)
	}
	if got := b.docker.count("volume rm museion_rustfs"); got != 1 {
		t.Errorf("%d removals of the volume, want 1: %v", got, b.docker.calls)
	}
	problem := b.ask.asked[len(b.ask.asked)-1]
	for _, part := range []string{"dial http://localhost:9000: localhost refused ***", "at http://localhost:9000 must accept", "not only on 127.0.0.1"} {
		if !strings.Contains(problem, part) {
			t.Errorf("asked %q, want %q", problem, part)
		}
	}
	if strings.Contains(strings.Join(b.ask.asked, "\n"), testSecretKey) || strings.Contains(problem, hostAlias) {
		t.Errorf("asked %q", b.ask.asked)
	}
}

func TestRustFSDoesNotStart(t *testing.T) {
	for ps, asked := range map[string]string{
		"bucket exited 1 \nrustfs running 0 healthy":           "storage",
		"rustfs running 0 unhealthy":                           "storage",
		"rustfs restarting 1":                                  "storage",
		"bucket created 0 \nrustfs running 0 starting\ndb x 1": "database",
	} {
		b := newBench(t)
		if err := generatedRustFS(&b.answers); err != nil {
			t.Fatal(err)
		}
		b.docker.outputs["compose ps -a"] = ps
		delete(b.docker.outputs, "compose ps")
		b.docker.upErrors = []error{errors.New("unhealthy")}
		b.ask.script["storage"] = []step{func(a *answers) error { a.S3 = s3{}; return nil }}
		b.ask.script["database"] = []step{sameAnswers}
		if err := b.run(t); err != nil {
			t.Fatal(err)
		}
		if got := b.ask.asked[2]; !strings.HasPrefix(got, asked+": ") {
			t.Errorf("%q: asked %q, want the %s", ps, got, asked)
		}
		b.wants(t, "compose down", 1, "POST /auth/register", 1)
	}
}

func TestDatabaseWithAccountsSaysWhatToGive(t *testing.T) {
	b := newBench(t)
	b.server.needsSetup = false
	b.answers.S3 = s3{
		Kind: storageOther, Bucket: "books", Region: "auto", Prefix: "shelf", PathStyle: true,
		Endpoint: "http://localhost:9000", AccessKey: testAccessKey, SecretKey: testSecretKey,
	}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		"the bucket books", "the region auto", "the folder shelf", "the endpoint http://localhost:9000",
		"written as http://host.docker.internal:9000", "path-style",
	} {
		if !strings.Contains(b.out.String(), part) {
			t.Errorf("no %q in\n%s", part, b.out)
		}
	}
}

// A continued installation offers its RustFS again, with the keys it has.
func TestContinueWithRustFS(t *testing.T) {
	for name, keep := range map[string]bool{"kept": true, "dropped": false} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			if err := generatedRustFS(&b.answers); err != nil {
				t.Fatal(err)
			}
			b.existing(t)
			b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
			var offered s3
			b.ask.script["storage"] = []step{func(a *answers) error {
				offered = a.S3
				if !keep {
					a.S3 = s3{}
				}
				return nil
			}}
			if err := b.run(t); err != nil {
				t.Fatal(err)
			}
			if offered.Kind != storageRustFS || offered.AccessKey != testAccessKey || offered.SecretKey != testSecretKey {
				t.Errorf("offered %q", offered.Kind)
			}
			b.wants(t, "compose up -d", 2, "POST /auth/register", 1)
			b.wantsRustFS(t, b.docker.envs[1], keep)
		})
	}
}

// On a continued run the volume is not known to be empty, nor its name to be of this
// project, so switching away from RustFS after a refusal leaves it.
func TestContinueNeverRemovesTheRustFSVolume(t *testing.T) {
	b := newBench(t)
	if err := generatedRustFS(&b.answers); err != nil {
		t.Fatal(err)
	}
	b.existing(t)
	b.server.replies["PUT /settings/storage"] = []reply{{http.StatusBadRequest, "no"}}
	b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
	b.ask.script["storage"] = []step{
		func(*answers) error { return nil },
		func(a *answers) error { a.S3 = s3{}; return nil },
	}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	b.wants(t, "compose up -d", 3, "PUT /settings/storage", 1)
	if got := b.docker.count("volume rm museion_rustfs"); got != 0 {
		t.Errorf("the volume was removed: %v", b.docker.calls)
	}
}

// wantsRustFS checks env, as at the last up, and the end of the S3 setup.
func (b *bench) wantsRustFS(t *testing.T, env string, keep bool) {
	t.Helper()
	if got := strings.Contains(envValue(env, "COMPOSE_FILE"), rustfsFile); got != keep {
		t.Errorf("RustFS in the files = %v: %s", got, envValue(env, "COMPOSE_FILE"))
	}
	if got := envValue(env, "AWS_SECRET_ACCESS_KEY") != ""; got != keep {
		t.Errorf("keys in .env = %v", got)
	}
	if got := b.env(t, s3Key); got != s3Done {
		t.Errorf("%s=%s", s3Key, got)
	}
}

// The .env that the version before this one wrote has no key of RustFS.
func TestContinueInstallationOfTheVersionBefore(t *testing.T) {
	b := newBench(t)
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	env := envMarker + "\nCOMPOSE_FILE=compose.yaml\nMUSEION_PORT=" + b.answers.Port +
		"\nSETUP_TOKEN=SETUPTOKEN234567\nMUSEION_S3=pending\n"
	for name, content := range map[string]string{envFile: env, composeFile: "old\n"} {
		if err := os.WriteFile(filepath.Join(b.dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
	b.ask.script["storage"] = []step{generatedRustFS}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	if got := b.env(t, "COMPOSE_FILE"); got != "compose.yaml:compose.rustfs.yaml" {
		t.Errorf("COMPOSE_FILE=%s", got)
	}
	b.wants(t, "compose up -d", 2, "PUT /settings/storage", 1)
}

func TestRustFSKeysWrittenByHand(t *testing.T) {
	dir := t.TempDir()
	env := "COMPOSE_FILE=compose.yaml:compose.rustfs.yaml\nAWS_ACCESS_KEY_ID=\"a b\"\nAWS_SECRET_ACCESS_KEY=c\n"
	if err := os.WriteFile(filepath.Join(dir, envFile), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := installedRustFS(t.Context(), envDocker(dir))
	if err != nil || s.Kind != storageRustFS || s.AccessKey != "a b" || s.SecretKey != "c" {
		t.Errorf("%q with the keys %q %q, %v", s.Kind, s.AccessKey, s.SecretKey, err)
	}
}
