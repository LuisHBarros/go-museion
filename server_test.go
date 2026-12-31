package main

import (
	"bufio"
	"cmp"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"go-museion/internal/platform/db/dbtest"
)

// runMainEnv makes the test binary behave as the server, so that the tests can check
// how a real process starts and stops.
const runMainEnv = "MUSEION_TEST_RUN_MAIN"

// versionEnv, if set, is the version of that server. A test binary is a development build,
// which cannot update anything.
const versionEnv = "MUSEION_TEST_VERSION"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		version = cmp.Or(os.Getenv(versionEnv), version)
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// serverCommand returns the server as a process on a free port. The temporary
// working directory and the explicit environment keep it away from the repository's
// .env and database.
func serverCommand(t *testing.T, env ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, exe)
	cmd.Dir = t.TempDir()
	cmd.Env = append([]string{
		runMainEnv + "=1", "PORT=0", "DATA_DIR=" + filepath.Join(cmd.Dir, "data"),
		"GORACE=atexit_sleep_ms=0",              // under -race, don't wait 1s at the exit
		"GOCOVERDIR=" + os.Getenv("GOCOVERDIR"), // set by go test -cover, to count what this process runs
	}, env...)
	return cmd
}

// serverDatabase makes a database that the server itself migrated, as it does not start on
// any other, and returns the variables that name it.
func serverDatabase(t *testing.T) (env []string) {
	t.Helper()
	o := dbtest.Empty(t)
	env = []string{
		"DB_DRIVER=" + o.Driver, "DB_NAME=" + o.Name, "DB_HOST=" + o.Host,
		"DB_PORT=" + o.Port, "DB_USER=" + o.User, "DB_PASSWORD=" + o.Password,
	}
	if code, out := runServer(t, []string{"migrate", "up"}, env...); code != 0 {
		t.Fatalf("migrate: exit code %d; output:\n%s", code, out)
	}
	return env
}

// serveUntilReady starts the server on an empty database, calls ready with the addresses
// it listens on, stops it with SIGTERM and returns its log. metrics is empty if it does
// not serve any.
func serveUntilReady(t *testing.T, ready func(api, metrics string), env ...string) string {
	t.Helper()
	cmd := serverCommand(t, append(serverDatabase(t), env...)...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	var metrics string
	for lines := bufio.NewScanner(stderr); lines.Scan(); {
		line := lines.Text()
		log.WriteString(line + "\n")
		_, addr, _ := strings.Cut(line, "addr=")
		switch {
		case strings.Contains(line, "Serving metrics"):
			metrics = addr
		case strings.Contains(line, "Starting server"):
			ready(addr, metrics)
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("server: %v, want a clean exit; log:\n%s", err, &log)
	}
	return log.String()
}

func TestServerStopsOnSIGTERM(t *testing.T) {
	log := serveUntilReady(t, func(_, metrics string) {
		if metrics != "" {
			t.Errorf("metrics on %s without METRICS_ADDR", metrics)
		}
	})
	// There are no users and no SETUP_TOKEN, so it makes one, for the operator to read.
	if n := strings.Count(log, "setup_token="); n != 1 {
		t.Errorf("logged %d setup tokens, want 1; log:\n%s", n, log)
	}
}

// The metrics have an address of their own, and the API does not serve them.
func TestServerMetricsAddress(t *testing.T) {
	log := serveUntilReady(t, func(api, metrics string) {
		for addr, want := range map[string]int{api: http.StatusNotFound, metrics: http.StatusOK} {
			_, port, err := net.SplitHostPort(strings.Trim(addr, `"`))
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequestWithContext(t.Context(), "GET", "http://127.0.0.1:"+port+"/metrics", nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode != want {
				t.Errorf("GET %s/metrics = %d, want %d", addr, res.StatusCode, want)
			}
		}
	}, "METRICS_ADDR=127.0.0.1:0")
	if !strings.Contains(log, "Shutting down") {
		t.Errorf("no graceful shutdown; log:\n%s", log)
	}
}

func TestServerFailsWithoutDatabase(t *testing.T) {
	out, err := serverCommand(t, "DB_DRIVER=oracle").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "could not connect to database") {
		t.Errorf("server: %v, want it to fail on the database; output:\n%s", err, out)
	}
}

func TestServerRefusesShortSetupToken(t *testing.T) {
	const token = "fifteen-letters"
	out, err := serverCommand(t, "DB_DRIVER=sqlite", "DB_NAME=test.db", "SETUP_TOKEN="+token).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "SETUP_TOKEN must have at least 16 characters") || strings.Contains(string(out), token) {
		t.Errorf("server: %v, want it to refuse the token without showing it; output:\n%s", err, out)
	}
}

func TestDBHealth(t *testing.T) {
	conn, _ := dbtest.Open(t)
	handler := dbHealth(conn, slog.New(slog.DiscardHandler))
	check := func(want int) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/health/db", nil))
		if rec.Code != want {
			t.Errorf("status = %d %s, want %d", rec.Code, rec.Body, want)
		}
	}
	check(http.StatusOK)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	check(http.StatusServiceUnavailable)
}

func TestHealth(t *testing.T) {
	newTestServer(t).do(t, jsonRequest(t, "GET", "/health", ""), "", 200, nil)
}
