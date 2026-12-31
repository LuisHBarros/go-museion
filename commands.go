// Command go-museion serves the HTTP API. It reads its settings from the
// environment and an optional .env file (see config.Load).
//
//	server                   serve the API
//	server migrate up        apply every pending migration
//	server migrate down [N]  roll back the last N migrations, 1 by default
//	server migrate status    list the migrations
//	server install           set up a server on this machine with Docker Compose
//	server update            update a server that install set up to the version of this program
//	server healthcheck       exit 0 if the server on this machine and its database answer, or 1
//	server version           print the version, commit and build date
package main

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"go-museion/internal/installer"
	"go-museion/internal/modules/auth"
	"go-museion/internal/platform/config"
	"go-museion/internal/platform/migrate"
	"go-museion/migrations"
)

// Set by the build with -ldflags "-X main.version=...".
var (
	version = "dev"
	commit  = ""
	date    = ""
)

// composeFiles are what the installer copies, so that the binary needs no checkout.
//
//go:embed compose.yaml compose.postgres.yaml compose.mysql.yaml compose.rustfs.yaml
var composeFiles embed.FS

// errUsage means the command line is wrong: main prints the usage and exits 2.
var errUsage = errors.New("usage: server [migrate " + migrate.Usage + " | install | update | healthcheck | version]")

func init() {
	// A build from a git checkout without the flags still knows its commit.
	info, ok := debug.ReadBuildInfo()
	if !ok || commit != "" {
		return
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.time":
			date = s.Value
		}
	}
}

func main() {
	err := command(os.Args[1:])
	if errors.Is(err, errUsage) || errors.Is(err, migrate.ErrUsage) {
		_, _ = fmt.Fprintln(os.Stderr, errUsage)
		os.Exit(2)
	}
	if _, ok := errors.AsType[installError](err); ok {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err != nil {
		slog.Error("museion failed", "err", err)
		os.Exit(1)
	}
}

// command runs the subcommand in args, or the server if there is none.
func command(args []string) error {
	if len(args) == 0 {
		return run()
	}
	switch name, args := args[0], args[1:]; {
	case name == "migrate":
		return runMigrate(args)
	case name == "install" && len(args) == 0:
		return runInstall()
	case name == "update" && len(args) == 0:
		return runUpdate()
	case name == "healthcheck" && len(args) == 0:
		return healthcheck()
	case name == "version" && len(args) == 0:
		_, err := fmt.Printf("museion %s, commit %s, built %s\n", version, cmp.Or(commit, "unknown"), cmp.Or(date, "unknown"))
		return err
	default:
		return errUsage
	}
}

func runMigrate(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("could not load config: %w", err)
	}
	// SQLite and Postgres roll back a migration that is interrupted. MySQL cannot, so it
	// finishes the file first, and compose.yaml gives it the time.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return migrate.Run(ctx, cfg.DBOptions(), migrations.Files, os.Stdout, args)
}

// installError is an error of the installer. It is for the person at the terminal, so
// main prints it as it is, not as a log line.
type installError struct{ error }

func (e installError) Unwrap() error { return e.error }

func runInstall() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := installer.Run(ctx, installerOptions()); err != nil {
		return installError{err}
	}
	return nil
}

func runUpdate() error {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// A closed terminal or a lost SSH connection ends an update as Ctrl+C does. With nohup the
	// signal is ignored, and NotifyContext would turn it on again.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	// In a pipe such as "| tee log", Ctrl+C ends the reader as well. Without this, the next line
	// that is printed would end the update before it has put the server back.
	signal.Ignore(syscall.SIGPIPE)
	opts := installerOptions()
	// The signal often comes twice, and to docker too. What this process ignores, the
	// programs that it starts from then on ignore as well.
	opts.CleaningUp = func() { signal.Ignore(syscall.SIGHUP) }
	if err := installer.Update(ctx, opts); err != nil {
		return installError{err}
	}
	return nil
}

func installerOptions() installer.Options {
	return installer.Options{
		Version:       imageTag(version),
		Compose:       composeFiles,
		CheckUsername: checkUsername,
		CheckEmail:    checkEmail,
		CheckPassword: checkPassword,
		Out:           os.Stdout,
	}
}

// imageTag is the tag of the image of this version. The releases have no "v", and a
// development build takes what was built from master.
func imageTag(version string) string {
	if version == "dev" {
		return "edge"
	}
	return strings.TrimPrefix(version, "v")
}

// The checks ask auth, which needs a whole account: the other values are good ones.
func checkUsername(username string) error {
	_, err := auth.NewUser(username, "someone@example.com", "hash", auth.RoleUser)
	return accountProblem(err)
}

func checkEmail(email string) error {
	_, err := auth.NewUser("someone", email, "hash", auth.RoleUser)
	return accountProblem(err)
}

func checkPassword(password string) error {
	return accountProblem(auth.CheckPassword(password))
}

// accountProblem says an error of auth in words to show under a field.
func accountProblem(err error) error {
	if err == nil {
		return nil
	}
	for _, problem := range []struct {
		is   error
		text string
	}{
		{auth.ErrEmptyUsernameOnUser, "type a user name"},
		{auth.ErrMinUsernameLength, "the user name needs at least 4 characters"},
		{auth.ErrMaxUsernameLength, "the user name can have 64 characters at most"},
		{auth.ErrUsernameHasAccent, "the user name cannot have accented letters"},
		{auth.ErrUsernameSpecialChar, `the user name can only have letters, digits, "_", "." and "-"`},
		{auth.ErrEmptyEmailOnUser, "type an email address"},
		{auth.ErrMinEmailLength, "the email address needs at least 10 characters"},
		{auth.ErrMaxEmailLength, "the email address can have 254 characters at most"},
		{auth.ErrInvalidEmail, "this is not an email address"},
		{auth.ErrWeakPassword, "use at least 6 characters, with a letter, a digit and a symbol"},
		{auth.ErrPasswordTooLong, "the password can have 256 characters at most"},
	} {
		if errors.Is(err, problem.is) {
			return errors.New(problem.text)
		}
	}
	return err
}

// healthcheckTimeout is longer than the 2 seconds /health/db waits for the database.
const healthcheckTimeout = 4 * time.Second

// healthcheck asks the server on this machine whether it and its database work. The
// image has no shell nor curl to do it.
func healthcheck() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("could not load config: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost:"+cfg.Port+"/health/db", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, res.Body)
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: %s", res.Status)
	}
	return nil
}
