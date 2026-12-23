package main

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go-museion/internal/platform/db"
)

// runServer runs a subcommand of the server and returns its exit code and output.
func runServer(t *testing.T, args []string, env ...string) (code int, output string) {
	t.Helper()
	cmd := serverCommand(t, env...)
	cmd.Args = append(cmd.Args, args...)
	out, err := cmd.CombinedOutput()
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

func TestServerChecksMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	env := []string{"DB_DRIVER=sqlite", "DB_NAME=" + path}
	migrateTo := func(args ...string) {
		t.Helper()
		if code, out := runServer(t, append([]string{"migrate"}, args...), env...); code != 0 {
			t.Fatalf("migrate %v: exit code %d; output:\n%s", args, code, out)
		}
	}
	refuses := func(want string) {
		t.Helper()
		if code, out := runServer(t, nil, env...); code != 1 || !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("server: exit code %d, want 1 and %q; output:\n%s", code, want, out)
		}
	}
	refuses(`database is \d+ migrations behind, run: server migrate up`) // never migrated
	migrateTo("up")
	migrateTo("down", "2")
	refuses(`database is 2 migrations behind, run: server migrate up`)
	migrateTo("up")
	migrateTo("down")
	refuses(`database is 1 migration behind, run: server migrate up`)
	migrateTo("up")

	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO schema_migrations VALUES (9000, '')`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	refuses(`database has migration 9000, which this version does not know: run the newer version`)
}

func TestHealthcheck(t *testing.T) {
	conn, _, err := db.Open(t.Context(), db.Options{Driver: "sqlite", Name: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/db", dbHealth(conn, slog.New(slog.DiscardHandler)))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want int, message string) {
		t.Helper()
		// The last PORT wins over the one of serverCommand.
		if code, out := runServer(t, []string{"healthcheck"}, "PORT="+u.Port()); code != want || !strings.Contains(out, message) {
			t.Errorf("healthcheck: exit code %d, want %d and %q; output:\n%s", code, want, message, out)
		}
	}
	check(0, "")
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	check(1, "unhealthy: 503") // the database is down
	srv.Close()
	check(1, "refused") // the server is down
}

func TestVersionAndUsage(t *testing.T) {
	if code, out := runServer(t, []string{"version"}); code != 0 || !strings.HasPrefix(out, "museion dev, commit ") {
		t.Errorf("version: exit code %d, output %q", code, out)
	}
	for _, args := range [][]string{{"serve"}, {"version", "x"}, {"migrate"}, {"migrate", "sideways"}} {
		if code, out := runServer(t, args); code != 2 || !strings.Contains(out, "usage: server [migrate up") {
			t.Errorf("%v: exit code %d, want 2 and the usage; output:\n%s", args, code, out)
		}
	}
}
