package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	// lockFile is what an update locks in the installation folder.
	lockFile = ".museion-update.lock"

	versionKey = "MUSEION_VERSION"

	// byHand ends the refusal of what this command cannot update.
	byHand = "nothing was changed; to update by hand, see " + readme + "/deployment.md#upgrades"
)

var errLocked = errors.New("another update of this folder is running")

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
		if left, ok := errors.AsType[leftError](err); ok {
			in.out.fail("The update was interrupted", left.Error())
		}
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
		return in.explain(ctx, d, err, in.askUpdate.confirmShowConfig)
	}
	unlock, err := lockDir(dir)
	if err != nil {
		return fmt.Errorf("could not start the update of %s: %w", dir, err)
	}
	defer unlock()
	// Read under the lock: an update that has just ended may have changed it.
	config, err := readConfig(ctx, d)
	if err != nil {
		return err
	}
	from := imageTag(config.images["server"])
	newer, err := isUpdate(dir, from, in.opts.Version)
	if err != nil {
		return err
	}
	// Before the versions count as the same: an update that stopped halfway has changed that
	// of .env already.
	unfinished, finished, err := findUnfinished(ctx, d, config, from)
	if finished {
		err = restoreState(dir, nil)
	}
	if err != nil {
		return err
	}
	run := updateRun{from: from, current: config, unfinished: unfinished}
	switch {
	case len(unfinished) > 0:
		in.out.step("The update from version " + unfinished[0].From + " to " + unfinished[0].To + " did not finish; " +
			whereBackups(dir, unfinished))
		if !newer {
			run.from = unfinished[0].From
		}
	case !newer:
		in.out.step(dir + " already has version " + from + ": there is nothing to update")
		return nil
	}
	return in.updateFrom(ctx, d, run)
}

// updateFrom updates the installation of d.
func (in *installer) updateFrom(ctx context.Context, d docker, run updateRun) (err error) {
	staging, err := makeStaging(d.dir)
	if err != nil {
		return fmt.Errorf("%w; nothing was changed", err)
	}
	defer func() { err = errors.Join(err, removeStaging(d.dir)) }()
	if run.resumes(in.opts.Version) {
		return in.resumeUpdate(ctx, d, staging, run)
	}
	staged, err := in.getReady(ctx, d, staging, run)
	if err != nil {
		return err
	}
	state, err := in.switchVersion(ctx, d, run, staged.installed)
	if err != nil {
		return err
	}
	updates := append([]updateState{state}, run.unfinished...)
	if err := in.startNew(ctx, d, staged.names); err != nil {
		return notFinished(d.dir, updates, err)
	}
	return in.updated(d, updates)
}

// getReady does all that changes neither the files nor the containers of the installation:
// it checks the new files, asks the user and downloads the images.
func (in *installer) getReady(ctx context.Context, d docker, staging string, run updateRun) (stagedFiles, error) {
	staged, err := in.stage(ctx, d, staging)
	if err != nil {
		return stagedFiles{}, fmt.Errorf("could not prepare the files of version %s: %w; %s", in.opts.Version, err, byHand)
	}
	images, err := in.checkStaged(ctx, staged, run.current)
	if err != nil {
		return stagedFiles{}, err
	}
	if err := in.confirmUpdate(ctx, d.dir, run); err != nil {
		return stagedFiles{}, err
	}
	return staged, in.download(ctx, staged.all, images)
}

// confirmUpdate asks whether to go on, and for a database that backUp cannot copy, whether
// the user has a backup. For an update that is resumed, they said so before it began.
func (in *installer) confirmUpdate(ctx context.Context, dir string, run updateRun) error {
	if err := in.askUpdate.confirmUpdate(ctx, dir, run.from, in.opts.Version); err != nil {
		return err
	}
	if run.current.database.kind() != "" || run.resumes(in.opts.Version) {
		return nil
	}
	return in.askUpdate.confirmBackup(ctx)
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
	config, err := readConfig(ctx, d)
	if err != nil {
		return err
	}
	other, err := projectElsewhere(ctx, d, config.project)
	if err != nil {
		return err
	}
	if other != "" {
		return fmt.Errorf("docker runs the project %q of this folder from another one, %s; %s", config.project, other, byHand)
	}
	return nil
}

// readConfig asks compose for the project and the version. Only compose knows all the
// ways to write .env, and what an override changes.
func readConfig(ctx context.Context, d docker) (composeConfig, error) {
	config, err := d.config(ctx)
	if err != nil {
		return composeConfig{}, fmt.Errorf("could not read the installation in %s: %w; %s", d.dir, err, byHand)
	}
	return config, nil
}

// imageTag is the tag of an image, or "". With a digest it is no release: the digest
// says what runs.
func imageTag(image string) string {
	_, tag, _ := strings.Cut(image[strings.LastIndex(image, "/")+1:], ":")
	return tag
}

// isUpdate reports whether to is newer than from, the version installed in dir. It is
// false for the same version, and an error for an older one and for what cannot be
// compared.
func isUpdate(dir, from, to string) (bool, error) {
	installed, ok := parseRelease(from)
	if !ok {
		return false, fmt.Errorf("the server in %s has version %q, from %s in .env or an override, not an exact release"+
			" such as 1.4.0; %s", dir, from, versionKey, byHand)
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

// majorChanged reports whether the second image of a database has another major version than
// the first, or may have one because a tag does not say it.
func majorChanged(oldImage, newImage string) bool {
	if oldImage == newImage {
		return false
	}
	from := majorVersion(oldImage)
	return from == "" || from != majorVersion(newImage)
}

// majorVersion is the number that the tag of an image starts with, or "".
func majorVersion(image string) string {
	name, _, _ := strings.Cut(image, "@") // a digest has a colon too
	tag := imageTag(name)
	return tag[:len(tag)-len(strings.TrimLeft(tag, "0123456789"))]
}
