package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// stateFile, in the installation folder, is the record of an update until it is finished.
const stateFile = ".museion-update.json"

// updateState is the record of an update that has its backup. The version in .env says
// whether the update went on from there: it changes right after the record is written.
type updateState struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Backup string `json:"backup"` // its folder, from the installation folder
}

// readUpdateState reads the record in dir. found is false if there is none.
func readUpdateState(dir string) (s updateState, found bool, err error) {
	data, err := os.ReadFile(filepath.Join(dir, stateFile)) // #nosec G304 -- the folder the user chose
	if errors.Is(err, fs.ErrNotExist) {
		return updateState{}, false, nil
	}
	if err != nil {
		return updateState{}, false, fmt.Errorf("read %s: %w", stateFile, err)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return updateState{}, false, fmt.Errorf("read %s: %w", stateFile, err)
	}
	if s.From == "" || s.To == "" || !filepath.IsLocal(s.Backup) {
		return updateState{}, false, fmt.Errorf("read %s: it does not name two versions and a backup", stateFile)
	}
	return s, true, nil
}

func writeUpdateState(dir string, s updateState) error {
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("write %s: %w", stateFile, err)
	}
	return writeFile(dir, stateFile, append(data, '\n'))
}

// restoreState puts back the record that was there before an update wrote its own, or
// removes that if there was none.
func restoreState(dir string, before []updateState) error {
	if len(before) > 0 {
		return writeUpdateState(dir, before[0])
	}
	if err := removeFiles(dir, stateFile); err != nil {
		return fmt.Errorf("remove the record of the update: %w", err)
	}
	return nil
}

// readUpdates are the updates of the record in dir, the last one first: a backup that was
// made while an earlier update was not finished has the record of that one.
func readUpdates(dir string) (updates []updateState, err error) {
	for folder := dir; ; {
		state, found, err := readUpdateState(folder)
		if err != nil {
			return nil, err
		}
		if !found || slices.Contains(updates, state) {
			return updates, nil
		}
		updates = append(updates, state)
		folder = filepath.Join(dir, state.Backup)
	}
}

// findUnfinished are the updates that did not finish, the last one first, which is one to
// version, the installed one. It removes the record of one that finished.
func findUnfinished(ctx context.Context, d docker, config composeConfig, version string) ([]updateState, error) {
	updates, err := readUpdates(d.dir)
	if err != nil {
		return nil, fmt.Errorf("an earlier update left a record in %s that cannot be used, so nobody knows whether it"+
			" finished or where its backup is: %w; %s", d.dir, err, byHand)
	}
	// The later ones switched nothing, or the user went back.
	for len(updates) > 0 && updates[0].To != version {
		updates = updates[1:]
	}
	if len(updates) == 0 {
		return nil, nil
	}
	containers, err := d.containers(ctx, config.project)
	if err != nil {
		return nil, fmt.Errorf("%w; nothing was changed", err)
	}
	if server := containers["server"]; server.runs() && server.healthy && server.image == config.images["server"] {
		return nil, restoreState(d.dir, nil)
	}
	state := updates[0]
	if info, err := os.Stat(filepath.Join(d.dir, state.Backup)); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("the update from %s to %s did not finish, and its backup %s is not in %s any more: put it"+
			" back and run this again; %s", state.From, state.To, state.Backup, d.dir, byHand)
	}
	return updates, nil
}

// syncDir waits until the names in dir are on the disk, where the system can do that for a
// folder. Where it cannot, only a power cut could make a difference.
func syncDir(dir string) {
	f, err := os.Open(dir) // #nosec G304 -- the folder the user chose, or that of the backups
	if err == nil {
		_ = errors.Join(f.Sync(), f.Close())
	}
}
