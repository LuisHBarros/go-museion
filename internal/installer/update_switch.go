package installer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
)

// leftError says that the installation is not as it was. The user must read it also after
// Ctrl+C, which hides the other errors.
type leftError struct{ error }

func (e leftError) Unwrap() error { return e.error }

// filesUnchanged ends the errors from before the switch.
const filesUnchanged = "the files of the installation were not changed"

// updateRun is what an update starts from.
type updateRun struct {
	from    string // the version before the update
	current composeConfig
	// unfinished are the earlier updates that did not finish, the last one first.
	unfinished []updateState
}

// resumes reports whether an update to version finishes the earlier one, with its backup.
func (r updateRun) resumes(version string) bool {
	return len(r.unfinished) > 0 && r.unfinished[0].To == version
}

// switchVersion makes the backup and changes the version in .env. If it fails, or after
// Ctrl+C, the files and the containers are as before.
func (in *installer) switchVersion(ctx context.Context, d docker, run updateRun, files []string) (state updateState, err error) {
	before, err := d.containers(ctx, run.current.project)
	if err != nil {
		return updateState{}, fmt.Errorf("%w; nothing was changed", err)
	}
	kind, stopping := run.current.database.kind(), false
	defer func() {
		if err != nil {
			err = errors.Join(err, in.putBack(ctx, d, before, kind, stopping))
		}
	}()
	in.out.busy("Preparing the backup")
	// Before the server stops: docker may not start it again if the database is not healthy.
	if err := d.startForBackup(ctx, before, kind); err != nil {
		return updateState{}, fmt.Errorf("could not start what the backup needs: %w; %s", err, filesUnchanged)
	}
	partial, err := makeBackupFolder(d.dir, run.from, in.opts.Version)
	if err != nil {
		return updateState{}, fmt.Errorf("could not create a folder for the backup: %w; %s", err, filesUnchanged)
	}
	stopping = before["server"].runs()
	folder, err := in.backUp(ctx, d, partial, stopping, run, files)
	if err != nil {
		return updateState{}, err
	}
	backup, err := filepath.Rel(d.dir, folder)
	if err != nil {
		return updateState{}, fmt.Errorf("could not record the backup: %w", err)
	}
	state = updateState{From: run.from, To: in.opts.Version, Backup: filepath.ToSlash(backup)}
	return state, recordAndSwitch(ctx, d.dir, state, run.unfinished)
}

// recordAndSwitch writes the record, and then the version to .env. If it fails, the record
// is again the one before, or gone: it would keep the next update from making a backup.
func recordAndSwitch(ctx context.Context, dir string, state updateState, before []updateState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeUpdateState(dir, state); err != nil {
		return fmt.Errorf("could not record the backup: %w; %s", err, filesUnchanged)
	}
	syncDir(filepath.Join(dir, backupsDir))
	syncDir(dir)
	if err := setEnv(dir, map[string]string{versionKey: state.To}); err != nil {
		return errors.Join(fmt.Errorf("could not change the version: %w; %s", err, filesUnchanged), restoreState(dir, before))
	}
	return nil
}

// startNew replaces the compose files in names and starts the new version, whose number .env
// has already. After an error the old server stays down: what users write in it would not be
// in the backup.
func (in *installer) startNew(ctx context.Context, d docker, names []string) error {
	for _, name := range names {
		if err := copyFile(in.opts.Compose, d.dir, name); err != nil {
			return fmt.Errorf("could not replace a compose file: %w", err)
		}
	}
	syncDir(d.dir)
	in.out.busy("Starting version " + in.opts.Version)
	if err := d.up(ctx); err != nil {
		if ctx.Err() == nil {
			in.out.fail("Version "+in.opts.Version+" did not start", d.logs(ctx))
		}
		return err
	}
	return nil
}

// resumeUpdate finishes the last update in run.unfinished, with the backup of then.
func (in *installer) resumeUpdate(ctx context.Context, d docker, staging string, run updateRun) error {
	staged, err := in.getReady(ctx, d, staging, run)
	if errors.Is(err, ErrCancelled) {
		return err // the user left at the question
	}
	if err == nil {
		err = in.stopServerIfItRuns(ctx, d, run.current.project)
	}
	if err == nil {
		err = in.startNew(ctx, d, staged.names)
	}
	if err != nil {
		return notFinished(d.dir, run.unfinished, err)
	}
	return in.updated(d, run.unfinished)
}

// stopServerIfItRuns stops a server that was started since the update that did not finish:
// the new version must not change the database under it.
func (in *installer) stopServerIfItRuns(ctx context.Context, d docker, project string) error {
	containers, err := d.containers(ctx, project)
	if err != nil || !containers["server"].runs() {
		return err
	}
	in.out.busy("Stopping the server")
	return d.stopServer(ctx)
}

// whereBackups names the backups of updates, the last of them first. Only that of the first
// update is surely from before all changes of the database.
func whereBackups(dir string, updates []updateState) string {
	first := updates[len(updates)-1]
	text := "the backup from before the update is in " + filepath.Join(dir, first.Backup)
	if len(updates) == 1 {
		return text
	}
	text = "the backup of version " + first.From + ", from before all updates that did not finish, is in " +
		filepath.Join(dir, first.Backup) + ": to go back, use that one, because an update can have changed half of the" +
		" database in the later ones"
	for _, u := range slices.Backward(updates[:len(updates)-1]) {
		text += ", " + filepath.Join(dir, u.Backup)
	}
	return text
}

// notFinished says how to go on after err, once .env has the new version. updates are the
// ones that did not finish, the last one first.
func notFinished(dir string, updates []updateState, err error) error {
	return leftError{fmt.Errorf("the update to version %s is not finished: %w; the server is stopped or did not become"+
		" healthy; run this again to finish the update; %s; to go back with a backup, see %s/deployment.md#upgrades",
		updates[0].To, err, whereBackups(dir, updates), readme)}
}

// updated ends updates whose server is healthy.
func (in *installer) updated(d docker, updates []updateState) error {
	err := restoreState(d.dir, nil)
	version := updates[0].To
	in.out.step("Version " + version + " is running")
	in.out.step("About going back: " + whereBackups(d.dir, updates))
	in.out.step("A backup is never removed automatically, and does not have the books, also not those in RustFS or other" +
		" object storage")
	in.out.step("The compose files of museion were replaced: if you had changed them, move your changes from the copies in" +
		" the backup to " + overrideFile)
	if err != nil {
		return fmt.Errorf("version %s is running, but %w", version, err)
	}
	return nil
}
