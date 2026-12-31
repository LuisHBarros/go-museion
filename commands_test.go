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

	"go-museion/internal/modules/auth"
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
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO schema_migrations VALUES (9000, '2030-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	refuses(`database has migration 9000, which this version does not know: run the newer version`)
}

// An older version must not touch a newer database: its "down" would skip the newer
// migration and roll back one that this depends on.
func TestMigrateRefusesNewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	env := []string{"DB_DRIVER=sqlite", "DB_NAME=" + path}
	if code, out := runServer(t, []string{"migrate", "up"}, env...); code != 0 {
		t.Fatalf("migrate up: exit code %d; output:\n%s", code, out)
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(t.Context(), `INSERT INTO schema_migrations VALUES (9000, '2030-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	recorded := func() (rows string) {
		t.Helper()
		if err := conn.QueryRowContext(t.Context(), `SELECT GROUP_CONCAT(version || ' ' || applied_at, '; ' ORDER BY version)
 FROM schema_migrations`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := recorded()
	for _, args := range [][]string{{"migrate", "up"}, {"migrate", "down"}, {"migrate", "down", "2"}} {
		const want = "database has migration 9000, which this version does not know: run the newer version"
		if code, out := runServer(t, args, env...); code != 1 || !strings.Contains(out, want) {
			t.Errorf("%v: exit code %d, want 1 and %q; output:\n%s", args, code, want, out)
		}
		if after := recorded(); after != before {
			t.Errorf("%v: schema_migrations has %s\nwant %s", args, after, before)
		}
	}
	if code, out := runServer(t, []string{"migrate", "status"}, env...); code != 0 || !strings.Contains(out, "unknown 9000\n") {
		t.Errorf("status: exit code %d, want 0 and the unknown version; output:\n%s", code, out)
	}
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
	for _, args := range [][]string{{"serve"}, {"version", "x"}, {"migrate"}, {"migrate", "sideways"}, {"install", "extra"}} {
		if code, out := runServer(t, args); code != 2 || !strings.Contains(out, "usage: server [migrate up") {
			t.Errorf("%v: exit code %d, want 2 and the usage; output:\n%s", args, code, out)
		}
	}
}

// The installer needs a terminal, and says so as plain text, not as a log line.
func TestInstallWithoutTerminal(t *testing.T) {
	env := []string{"TERM=dumb", "HOME=" + t.TempDir()}
	code, out := runServer(t, []string{"install"}, env...)
	if code != 1 || !strings.Contains(out, "\nthe installer needs a terminal") || strings.Contains(out, "museion failed") {
		t.Errorf("install: exit code %d, want 1 and a plain line; output:\n%s", code, out)
	}
	// Also here, so that the coverage counts it. The input of a test is empty.
	t.Setenv("TERM", "dumb")
	t.Setenv("HOME", t.TempDir())
	err := command([]string{"install"})
	if _, ok := errors.AsType[installError](err); !ok || !strings.Contains(err.Error(), "needs a terminal") {
		t.Errorf("command install = %v, want an installError about the terminal", err)
	}
}

func TestUsageNamesUpdate(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {"update", "extra"}} {
		code, out := runServer(t, args)
		if code != 2 || !strings.Contains(out, " | install | update | healthcheck | version]") {
			t.Errorf("%v: exit code %d, want 2 and a usage with update; output:\n%s", args, code, out)
		}
	}
}

// As the installer, an update needs a terminal, and says so as plain text.
func TestUpdateWithoutTerminal(t *testing.T) {
	code, out := runServer(t, []string{"update"}, "TERM=dumb", "HOME="+t.TempDir())
	if code != 1 || !strings.Contains(out, "\nthe installer needs a terminal") || strings.Contains(out, "museion failed") {
		t.Errorf("update: exit code %d, want 1 and a plain line; output:\n%s", code, out)
	}
	if !strings.Contains(out, "Update museion to edge") {
		t.Errorf("update does not say its version as an image tag; output:\n%s", out)
	}
	// Also here, so that the coverage counts it. The input of a test is empty.
	t.Setenv("TERM", "dumb")
	t.Setenv("HOME", t.TempDir())
	err := command([]string{"update"})
	if _, ok := errors.AsType[installError](err); !ok || !strings.Contains(err.Error(), "needs a terminal") {
		t.Errorf("command update = %v, want an installError about the terminal", err)
	}
}

func TestImageTag(t *testing.T) {
	for version, want := range map[string]string{"dev": "edge", "v0.1.0": "0.1.0", "0.1.0": "0.1.0", "edge": "edge"} {
		if got := imageTag(version); got != want {
			t.Errorf("imageTag(%q) = %q, want %q", version, got, want)
		}
	}
}

func TestAccountChecks(t *testing.T) {
	tests := []struct {
		name  string
		check func(string) error
		value string
		want  string // of the error, or empty for none
	}{
		{"name", checkUsername, "Ana.Maria", ""},
		{"no name", checkUsername, "", "type a user name"},
		{"short name", checkUsername, "ana", "at least 4"},
		{"long name", checkUsername, strings.Repeat("a", 65), "64"},
		{"accent", checkUsername, "joão", "accented"},
		{"space", checkUsername, "ana maria", "letters, digits"},
		{"email", checkEmail, "ana@example.com", ""},
		{"no email", checkEmail, "", "type an email"},
		{"short email", checkEmail, "a@b.pt", "at least 10"},
		{"long email", checkEmail, strings.Repeat("a", 250) + "@b.pt", "254"},
		{"not an email", checkEmail, "ana.example.com", "not an email"},
		{"password", checkPassword, "s3cret!", ""},
		{"weak password", checkPassword, "password", "a digit and a symbol"},
		{"long password", checkPassword, strings.Repeat("a1!", 100), "256"},
	}
	for _, tt := range tests {
		err := tt.check(tt.value)
		if (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
	if err := accountProblem(auth.ErrInvalidRole); !errors.Is(err, auth.ErrInvalidRole) {
		t.Errorf("an unknown error became %v", err)
	}
}
