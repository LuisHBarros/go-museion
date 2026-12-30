package installer

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

const (
	// lockFile is what an update locks in the installation folder.
	lockFile = ".museion-update.lock"

	versionKey = "MUSEION_VERSION"
	projectKey = "COMPOSE_PROJECT_NAME"

	// byHand ends the refusal of what this command cannot update.
	byHand = "nothing was changed; to update by hand, see " + readme + "/deployment.md#upgrades"
)

var errLocked = errors.New("another update of this folder is running")

// validProject matches the names that compose takes for a project.
var validProject = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Update brings an installation that the installer made to the version in opts.
func Update(ctx context.Context, opts Options) error {
	if ctx.Err() != nil {
		return ErrCancelled
	}
	f := newForm(opts)
	if !f.accessible && (!isTerminal(opts.Out) || !isTerminal(os.Stdin)) {
		return errNoTerminal
	}
	// Plain questions: the steps of the wizard are those of an installation.
	f.accessible = true
	in := newInstaller(opts, f, newPrinter(opts.Out))
	in.askUpdate = f
	return in.update(ctx)
}

func (in *installer) update(ctx context.Context) error {
	err := in.updateFolder(ctx)
	// Whatever failed after Ctrl-C failed because of it.
	if err != nil && ctx.Err() != nil {
		return ErrCancelled
	}
	return err
}

// updateFolder asks for the folder and updates the installation in it.
func (in *installer) updateFolder(ctx context.Context) error {
	in.out.title("Update museion to " + in.opts.Version)
	var dir string
	if err := in.askUpdate.updateFolder(ctx, &dir); err != nil {
		return err
	}
	d := docker{run: in.runner, dir: dir}
	if err := d.check(ctx); err != nil {
		return err
	}
	if err := checkInstallation(ctx, d); err != nil {
		return err
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return fmt.Errorf("could not start the update of %s: %w", dir, err)
	}
	defer unlock()
	// Read under the lock: an update that has just ended may have changed it.
	written, err := readEnv(dir, versionKey)
	if err != nil {
		return fmt.Errorf("could not read the installed version: %w", err)
	}
	from := unquoted(written)
	newer, err := isUpdate(dir, from, in.opts.Version)
	if err != nil {
		return err
	}
	if !newer {
		in.out.step(dir + " already has version " + from + ": there is nothing to update")
		return nil
	}
	if err := in.askUpdate.confirmUpdate(ctx, dir, from, in.opts.Version); err != nil {
		return err
	}
	return errors.New("the update is not available yet; " + byHand)
}

// checkInstallation refuses a folder that the installer did not make, and one whose
// project docker runs from another folder.
func checkInstallation(ctx context.Context, d docker) error {
	found, err := installed(d.dir)
	if err != nil {
		return fmt.Errorf("could not look for an installation in %s: %w", d.dir, err)
	}
	if !found {
		return fmt.Errorf("%s has no installation made by museion install; %s", d.dir, byHand)
	}
	env, err := readAll(d.dir, projectKey)
	if err != nil {
		return err
	}
	written := unquoted(env[projectKey])
	if written != "" && !validProject.MatchString(written) {
		return fmt.Errorf("%s in %s/.env is %q, which is not the name of a project; %s", projectKey, d.dir, written, byHand)
	}
	name := cmp.Or(written, projectName(d.dir))
	other, err := projectElsewhere(ctx, d, name)
	if err != nil {
		return err
	}
	if other != "" {
		return fmt.Errorf("docker runs the project %q of this folder from another one, %s; %s", name, other, byHand)
	}
	return nil
}

// isUpdate reports whether to is newer than from, the version installed in dir. It is
// false for the same version, and an error for an older one and for what cannot be
// compared.
func isUpdate(dir, from, to string) (bool, error) {
	installed, ok := parseRelease(from)
	if !ok {
		return false, fmt.Errorf("%s in %s/.env is %q, not an exact release such as 1.4.0; %s", versionKey, dir, from, byHand)
	}
	own, ok := parseRelease(to)
	if !ok {
		return false, fmt.Errorf("this program is version %q, not an exact release such as 1.4.0; %s", to, byHand)
	}
	order := own.compare(installed)
	if order < 0 {
		return false, fmt.Errorf("%s has version %s, and this program is the older %s: download the program of a newer"+
			" release, or, to go back to an older one, do it by hand; %s", dir, from, to, byHand)
	}
	return order > 0, nil
}

// unquoted is a value of .env without the quotes and the comment that somebody added by
// hand, as compose reads it. What it does not understand, such as a variable or a quote
// without its end, stays as it is, so that the caller refuses it.
func unquoted(written string) string {
	written = strings.TrimSpace(written)
	if written == "" || !strings.ContainsRune(`"'`, rune(written[0])) {
		value, _, _ := strings.Cut(written, " #")
		return strings.TrimSpace(value)
	}
	value, rest, closed := strings.Cut(written[1:], written[:1])
	rest = strings.TrimSpace(rest)
	if !closed || rest != "" && rest[0] != '#' {
		return written
	}
	return value
}
