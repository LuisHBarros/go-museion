package main

import (
	"bufio"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"go-museion/internal/platform/db"
)

// runMainEnv makes the test binary behave as the server, so that the tests can check
// how a real process starts and stops.
const runMainEnv = "MUSEION_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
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

func TestServerStopsOnSIGTERM(t *testing.T) {
	// The server reads its options at the start, so its database needs the tables.
	options := db.Options{Driver: "sqlite", Name: filepath.Join(t.TempDir(), "test.db")}
	migrated := newTestServerOn(t, options)
	migrated.stop()
	if err := migrated.conn.Close(); err != nil {
		t.Fatal(err)
	}

	cmd := serverCommand(t, "DB_DRIVER=sqlite", "DB_NAME="+options.Name)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	for lines := bufio.NewScanner(stderr); lines.Scan(); {
		log.WriteString(lines.Text() + "\n")
		if strings.Contains(lines.Text(), "Starting server") {
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("server: %v, want a clean exit; log:\n%s", err, &log)
	}
	if !strings.Contains(log.String(), "Shutting down") {
		t.Errorf("no graceful shutdown; log:\n%s", &log)
	}
	// There are no users and no SETUP_TOKEN, so it makes one, for the operator to read.
	if n := strings.Count(log.String(), "setup_token="); n != 1 {
		t.Errorf("logged %d setup tokens, want 1; log:\n%s", n, &log)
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
	conn, _, err := db.Open(t.Context(), db.Options{Driver: "sqlite", Name: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatal(err)
	}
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
