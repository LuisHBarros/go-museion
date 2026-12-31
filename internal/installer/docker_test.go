package installer

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// answer is what a scriptedRunner gives for one command.
type answer struct {
	out string
	err error
}

// scriptedRunner answers by the arguments, joined with spaces.
type scriptedRunner struct {
	answers map[string]answer
	calls   []string
}

func (r *scriptedRunner) output(_ context.Context, _ string, args ...string) (string, error) {
	call := strings.Join(args, " ")
	r.calls = append(r.calls, call)
	a, ok := r.answers[call]
	if !ok {
		return "", errors.New("unexpected command: " + call)
	}
	return a.out, a.err
}

func (r *scriptedRunner) show(ctx context.Context, dir string, args ...string) error {
	_, err := r.output(ctx, dir, args...)
	return err
}

func (r *scriptedRunner) stream(ctx context.Context, dir string, w io.Writer, args ...string) error {
	out, err := r.output(ctx, dir, args...)
	_, writeErr := io.WriteString(w, out)
	return errors.Join(err, writeErr)
}

const (
	versionCall = "version --format {{.Server.Version}}"
	composeCall = "compose version --short"
	helpCall    = "compose up --help"
	lsCall      = "compose ls -a --format json"
	volumeCall  = `volume ls --format {{.Name}} {{.Label "com.docker.compose.project"}}`
	psCall      = "compose ps -q server"
	inspectCall = "inspect -f {{range .NetworkSettings.Networks}}{{.Gateway}} {{end}} abc"
)

func TestCheck(t *testing.T) {
	ok := answer{out: "29.0.0\n"}
	help := answer{out: "--wait   --wait-timeout int"}
	failed := func(msg string) answer { return answer{err: errors.New(msg)} }
	for name, tc := range map[string]struct {
		version, compose, help answer
		want                   string
	}{
		"fine":          {ok, ok, help, ""},
		"not installed": {version: answer{err: exec.ErrNotFound}, want: "not installed"},
		"no permission": {version: failed("permission denied while trying to connect"), want: "docker group"},
		"not running":   {version: failed("failed to connect to the docker API"), want: "start it"},
		"cancelled":     {version: answer{err: context.Canceled}, want: "context canceled"},
		"no compose":    {version: ok, compose: failed("not a docker command"), want: "is missing"},
		"no help":       {version: ok, compose: ok, help: failed("boom"), want: "could not ask"},
		"old compose":   {version: ok, compose: ok, help: answer{out: "--wait"}, want: "too old"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &scriptedRunner{answers: map[string]answer{
				versionCall: tc.version, composeCall: tc.compose, helpCall: tc.help,
			}}
			err := docker{run: r, dir: "/x/museion"}.check(t.Context())
			checkError(t, err, tc.want)
		})
	}
}

// checkError wants no error if want is empty, and else one that has it.
func checkError(t *testing.T, err error, want string) {
	t.Helper()
	switch {
	case want == "" && err != nil:
		t.Fatalf("unexpected error: %v", err)
	case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
		t.Fatalf("error = %v, want one with %q", err, want)
	}
}

func TestRootless(t *testing.T) {
	const call = "info --format {{json .SecurityOptions}}"
	for name, tc := range map[string]struct {
		answer answer
		want   bool
		err    string
	}{
		"rootful":  {answer: answer{out: `["name=seccomp,profile=builtin"]`}},
		"rootless": {answer: answer{out: `["name=seccomp","name=rootless"]`}, want: true},
		"failed":   {answer: answer{err: errors.New("boom")}, err: "boom"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &scriptedRunner{answers: map[string]answer{call: tc.answer}}
			got, err := docker{run: r}.rootless(t.Context())
			checkError(t, err, tc.err)
			if got != tc.want {
				t.Fatalf("rootless = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNameFree(t *testing.T) {
	none := answer{out: "[]\n"}
	boom := answer{err: errors.New("boom")}
	for name, tc := range map[string]struct {
		dir            string
		projects       answer
		volumes        answer
		want           string
		wantNoCommands bool
	}{
		"free":             {projects: none, volumes: answer{out: "abc \nmuseion2_data museion2\n"}},
		"exited project":   {projects: answer{out: `[{"Name":"museion","Status":"exited(1)"}]`}, want: "another folder name"},
		"other project":    {projects: answer{out: `[{"Name":"museion2"}]`}, volumes: answer{}},
		"labelled volume":  {projects: none, volumes: answer{out: "old museion\n"}, want: "another folder name"},
		"unlabelled data":  {projects: none, volumes: answer{out: "museion_data \n"}, want: "another folder name"},
		"unlabelled db":    {projects: none, volumes: answer{out: "museion_db \n"}, want: "another folder name"},
		"unlabelled files": {projects: none, volumes: answer{out: "museion_rustfs \n"}, want: "another folder name"},
		"ls fails":         {projects: boom, want: "boom"},
		"ls is not JSON":   {projects: answer{out: "NAME"}, want: "could not read"},
		"volumes fail":     {projects: none, volumes: boom, want: "boom"},
		"unusable as name": {dir: "/x/___", want: "no letter or digit", wantNoCommands: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := &scriptedRunner{answers: map[string]answer{lsCall: tc.projects, volumeCall: tc.volumes}}
			dir := tc.dir
			if dir == "" {
				dir = "/x/Museion"
			}
			checkError(t, docker{run: r, dir: dir}.nameFree(t.Context()), tc.want)
			if tc.wantNoCommands && len(r.calls) != 0 {
				t.Fatalf("ran %v", r.calls)
			}
		})
	}
}

func TestUpLogsDown(t *testing.T) {
	r := &scriptedRunner{answers: map[string]answer{
		"compose up -d --wait --wait-timeout 300": {},
		"compose logs --no-color --tail 20":       {out: "server-1 | boom\n"},
		"compose down --volumes":                  {},
	}}
	d := docker{run: r, dir: "/x/museion"}
	if err := d.up(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := d.logs(t.Context()); got != "server-1 | boom" {
		t.Fatalf("logs = %q", got)
	}
	if err := d.down(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := (docker{run: &scriptedRunner{}}).logs(t.Context()); got != "" {
		t.Fatalf("logs after a failure = %q", got)
	}
}

func TestGateway(t *testing.T) {
	id := answer{out: "abc\n"}
	boom := answer{err: errors.New("boom")}
	for name, tc := range map[string]struct {
		ps, inspect answer
		want, err   string
	}{
		"found":         {ps: id, inspect: answer{out: "172.18.0.1 \n"}, want: "172.18.0.1"},
		"ps fails":      {ps: boom, err: "boom"},
		"no container":  {ps: answer{out: "\n"}, err: "not running"},
		"inspect fails": {ps: id, inspect: boom, err: "boom"},
		"empty":         {ps: id, inspect: answer{out: " \n"}, err: "gateway"},
		"not an IP":     {ps: id, inspect: answer{out: "<no value> "}, err: "gateway"},
		"two networks":  {ps: id, inspect: answer{out: "172.18.0.1 172.19.0.1 "}, err: "gateway"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &scriptedRunner{answers: map[string]answer{psCall: tc.ps, inspectCall: tc.inspect}}
			got, err := docker{run: r}.gateway(t.Context())
			checkError(t, err, tc.err)
			if got != tc.want {
				t.Fatalf("gateway = %q, want %q", got, tc.want)
			}
		})
	}
}

// The names are what `docker compose config` answers for these folders.
func TestProjectName(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/a/Museion":       "museion",
		"/srv/my.books/":        "mybooks",
		"/srv/_lead":            "lead",
		"/srv/-lead":            "lead",
		"/srv/__a-b_":           "a-b_",
		"/srv/123":              "123",
		"/srv/Ünïcode Books":    "ncodebooks",
		"/srv/İstanbul":         "istanbul",
		"/srv/.hidden":          "hidden",
		"/srv/a@b":              "ab",
		"/srv/...":              "",
		"/srv/___":              "",
		"/srv/Books/library v2": "libraryv2",
	} {
		if got := projectName(dir); got != want {
			t.Errorf("projectName(%q) = %q, want %q", dir, got, want)
		}
	}
}

func TestEnviron(t *testing.T) {
	env := []string{
		"PATH=/bin", "HOME=/h", "DOCKER_HOST=unix:///s", "DOCKER_CONTEXT=c", "DOCKER_CONFIG=/c",
		"PWD=/old", "COMPOSE_FILE=x.yaml", "COMPOSE_PROJECT_NAME=other", "MUSEION_PORT=1",
		"DB_PASSWORD=p", "SETUP_TOKEN=t", "AWS_PROFILE=p", "LOG_LEVEL=debug", "LOGNAME=me",
	}
	want := []string{
		"PATH=/bin", "HOME=/h", "DOCKER_HOST=unix:///s", "DOCKER_CONTEXT=c", "DOCKER_CONFIG=/c",
		"LOGNAME=me", "PWD=/srv/museion",
	}
	if got := environ(env, "/srv/museion"); !slices.Equal(got, want) {
		t.Fatalf("environ = %q, want %q", got, want)
	}
}

// TestEnvironHasNoComposeVariable reads the compose files, so that a new variable in
// one of them cannot come from the shell and win over .env.
func TestRustFSFailed(t *testing.T) {
	const call = "compose ps -a --format {{.Service}} {{.State}} {{.ExitCode}} {{.Health}}"
	for name, tc := range map[string]struct {
		ps   answer
		want bool
	}{
		"all good":         {answer{out: "bucket exited 0 \nrustfs running 0 healthy\nserver running 0 starting\n"}, false},
		"no bucket":        {answer{out: "bucket exited 1 \n"}, true},
		"unhealthy":        {answer{out: "rustfs running 0 unhealthy\n"}, true},
		"stopped":          {answer{out: "rustfs exited 1\n"}, true},
		"database instead": {answer{out: "db exited 1 \nbucket created 0 \n\n"}, false},
		"docker fails":     {answer{err: errors.New("boom")}, false},
	} {
		r := &scriptedRunner{answers: map[string]answer{call: tc.ps}}
		if got := (docker{run: r}).rustfsFailed(t.Context()); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestUpFlagsAndRemoveRustFSVolume(t *testing.T) {
	r := &scriptedRunner{answers: map[string]answer{
		"compose up -d --wait --wait-timeout 300 --remove-orphans": {},
	}}
	d := docker{run: r, dir: "/x/My Museion"}
	if err := d.up(t.Context(), "--remove-orphans"); err != nil {
		t.Fatal(err)
	}
	d.removeRustFSVolume(t.Context()) // best effort: the runner refuses it
	if got := r.calls[len(r.calls)-1]; got != "volume rm mymuseion_rustfs" {
		t.Errorf("ran %q", got)
	}
}

func TestEnvironHasNoComposeVariable(t *testing.T) {
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`\$\{?([A-Za-z_]\w*)`),            // ${NAME}
		regexp.MustCompile(`(?m)^\s+([A-Z][A-Z0-9_]*):\s*$`), // NAME: without a value
		regexp.MustCompile(`(?m)^\s+- ([A-Z][A-Z0-9_]*)\s*$`),
	}
	files, err := filepath.Glob("../../compose*.yaml")
	if err != nil || len(files) < 3 {
		t.Fatalf("compose files: %v, %v", files, err)
	}
	found := 0
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		clean := strings.ReplaceAll(string(text), "$$", "")
		for _, pattern := range patterns {
			for _, m := range pattern.FindAllStringSubmatch(clean, -1) {
				found++
				if !isComposeVariable(m[1]) {
					t.Errorf("%s takes %s from the environment: add it to composeVariables", file, m[1])
				}
			}
		}
	}
	if found < 10 {
		t.Fatalf("found only %d variables: the patterns no longer match", found)
	}
}

// fakeDocker puts a shell script named docker first in PATH.
func fakeDocker(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestTerminalRunner(t *testing.T) {
	fakeDocker(t, `echo "$1 $PWD [$SETUP_TOKEN]"; echo warning >&2; [ "$1" != fail ]`)
	t.Setenv("SETUP_TOKEN", "from-the-shell")
	dir := t.TempDir()
	var shown bytes.Buffer
	r := terminalRunner{out: &shown}

	out, err := r.output(t.Context(), dir, "info")
	if err != nil || out != "info "+dir+" []\n" {
		t.Fatalf("output = %q, %v", out, err)
	}
	_, err = r.output(t.Context(), dir, "fail")
	checkError(t, err, "warning")

	if err := r.show(t.Context(), dir, "up"); err != nil {
		t.Fatal(err)
	}
	if got := shown.String(); !strings.Contains(got, "up "+dir) || !strings.Contains(got, "warning") {
		t.Fatalf("shown = %q", got)
	}
	checkError(t, r.show(t.Context(), dir, "fail"), "docker fail")
}

// What docker says beside the dump would break it.
func TestTerminalRunnerStreams(t *testing.T) {
	fakeDocker(t, `echo "$1 $PWD [$SETUP_TOKEN]"; echo warning >&2; [ "$1" != fail ]`)
	t.Setenv("SETUP_TOKEN", "from-the-shell")
	dir := t.TempDir()
	var shown, streamed bytes.Buffer
	var r runner = terminalRunner{out: &shown}

	if err := r.stream(t.Context(), dir, &streamed, "exec"); err != nil {
		t.Errorf("stream = %v", err)
	}
	if got, want := streamed.String(), "exec "+dir+" []\n"; got != want {
		t.Errorf("streamed %q, want %q", got, want)
	}

	shown.Reset()
	err := r.stream(t.Context(), dir, io.Discard, "fail")
	checkError(t, err, "docker fail")
	if err != nil && !strings.Contains(shown.String()+err.Error(), "warning") {
		t.Errorf("stream = %v and showed %q, want what docker said", err, shown.String())
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, syscall.ENOSPC }

// Docker itself ends well: only the copy of what it prints knows that the disk is full.
func TestTerminalRunnerStreamsToAFullDisk(t *testing.T) {
	fakeDocker(t, "echo dump")
	if err := (terminalRunner{}).stream(t.Context(), t.TempDir(), fullDisk{}, "exec"); !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("stream = %v, want %v", err, syscall.ENOSPC)
	}
}

func TestTerminalRunnerWithoutDocker(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := terminalRunner{}.output(t.Context(), t.TempDir(), "info")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("error = %v, want exec.ErrNotFound", err)
	}
}

// A cancelled context interrupts docker, which can then stop cleanly.
func TestTerminalRunnerInterrupts(t *testing.T) {
	if signal.Ignored(os.Interrupt) {
		t.Skip("interrupts are ignored here, and so by the child too")
	}
	fakeDocker(t, `trap 'touch stopped; exit 130' INT; touch ready; while :; do sleep 0.05; done`)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- terminalRunner{}.show(ctx, dir, "up") }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "ready")); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("docker did not start")
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stopped")); err != nil {
		t.Fatalf("docker was not interrupted: %v", err)
	}
}
