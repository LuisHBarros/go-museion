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
// made while an earlier update was not finished has the record of that one. If the backup of
// the last one in updates is not there, gone is its path, and nobody knows of earlier ones.
func readUpdates(dir string) (updates []updateState, gone string, err error) {
	for folder := dir; ; {
		state, found, err := readUpdateState(folder)
		if err != nil {
			return nil, "", err
		}
		if !found || slices.Contains(updates, state) {
			return updates, "", nil
		}
		updates = append(updates, state)
		folder = filepath.Join(dir, state.Backup)
		if !isFolder(folder) {
			return updates, folder, nil
		}
	}
}

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// findUnfinished are the updates that did not finish, the last one first, which is one to
// version, the installed one. finished is true if there is a record of one that did. A backup
// that is not there is an error, unless the server is healthy with version: then all is
// finished.
func findUnfinished(
	ctx context.Context, d docker, config composeConfig, version string,
) (unfinished []updateState, finished bool, err error) {
	updates, gone, err := readUpdates(d.dir)
	if err != nil {
		return nil, false, fmt.Errorf("an earlier update left a record in %s that cannot be used, so nobody knows whether it"+
			" finished or where its backup is: %w; %s", d.dir, err, byHand)
	}
	// The later ones switched nothing, or the user went back.
	unfinished = updates
	for len(unfinished) > 0 && unfinished[0].To != version {
		unfinished = unfinished[1:]
	}
	if len(unfinished) == 0 && gone == "" {
		return nil, false, nil
	}
	containers, err := d.containers(ctx, config.project)
	if err != nil {
		return nil, false, fmt.Errorf("%w; nothing was changed", err)
	}
	if server := containers["server"]; server.runs() && server.healthy && server.image == config.images["server"] {
		return nil, len(unfinished) > 0, nil
	}
	if gone != "" {
		state := updates[len(updates)-1]
		wayOut := ""
		// Then this can also be an installation of which nobody knows that it is halfway.
		if len(unfinished) == 0 {
			wayOut = fmt.Sprintf("; or, if you went back to version %s by hand, start the server with \"docker compose up -d\""+
				" in %s first", version, d.dir)
		}
		return nil, false, fmt.Errorf("an earlier update did not finish, and the backup of the one from %s to %s is not there any"+
			" more, or is not a folder: put %s back and run museion update%s; %s", state.From, state.To, gone, wayOut, byHand)
	}
	return unfinished, false, nil
}

// syncDir waits until the names in dir are on the disk, where the system can do that for a
// folder. Where it cannot, only a power cut could make a difference.
func syncDir(dir string) {
	f, err := os.Open(dir) // #nosec G304 -- the folder the user chose, or that of the backups
	if err == nil {
		_ = errors.Join(f.Sync(), f.Close())
	}
}
