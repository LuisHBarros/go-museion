package installer

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// stagingDir, in the installation folder, has the files of the new version until they
	// replace those of the installation. The owner can have a folder with that name, so an
	// update only touches one that has stagingMark, and in it only the folder that the mark
	// names. That one has the files, also .env with the secrets.
	stagingDir = ".museion-update"

	stagingMark = "made-by-museion"
	markText    = "museion update made this folder, and removes it. Its files are in:\n"
	filesPrefix = "files-"
)

var (
	filesName = regexp.MustCompile(`^` + filesPrefix + `[A-Z2-7]{26}$`)

	// stagedNames match the files that an update stages, and what a writeFile that was
	// killed leaves of them.
	stagedNames = regexp.MustCompile(`^(?:` + strings.Join([]string{
		regexp.QuoteMeta(envFile), regexp.QuoteMeta(composeFile), regexp.QuoteMeta(postgresFile),
		regexp.QuoteMeta(mysqlFile), regexp.QuoteMeta(rustfsFile), regexp.QuoteMeta(probeFile),
	}, "|") + `)(?:\.\d+)?$`)
)

// makeStaging makes the staging folder in dir, in place of what a killed update left. It
// returns the folder for the files.
func makeStaging(dir string) (files string, err error) {
	if err := removeStaging(dir); err != nil {
		return "", err
	}
	// It gets its name only with the mark in it: without one, no update would remove it. A
	// kill before that leaves a folder that has no secret and is in nobody's way.
	made, err := os.MkdirTemp(dir, stagingDir+".new-*")
	if err != nil {
		return "", fmt.Errorf("create the folder for the new files: %w", err)
	}
	name := filesPrefix + rand.Text()
	err = os.Mkdir(filepath.Join(made, name), 0o700)
	if err == nil {
		err = writeFile(made, stagingMark, []byte(markText+name+"\n"))
	}
	if err == nil {
		err = os.Rename(made, filepath.Join(dir, stagingDir))
	}
	if err != nil {
		return "", fmt.Errorf("create the folder for the new files: %w", errors.Join(err, os.RemoveAll(made)))
	}
	return filepath.Join(dir, stagingDir, name), nil
}

// removeStaging removes the staging folder in dir, if there is one. What museion did not
// make stays, and is an error.
func removeStaging(dir string) error {
	staging := filepath.Join(dir, stagingDir)
	if _, err := os.Lstat(staging); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	name, ok := markedFiles(staging)
	if !ok {
		return fmt.Errorf("%s is not of museion update, which needs that name, so it was left as it is:"+
			" rename it, also where a compose file has it, or remove it if nothing uses it, and run this again", staging)
	}
	if err := removeFilesOf(filepath.Join(staging, name)); err != nil {
		return err
	}
	entries, err := os.ReadDir(staging)
	if err != nil {
		return fmt.Errorf("remove the folder of the new files: %w", err)
	}
	if len(entries) > 1 { // the mark is one
		return errOthersIn(staging)
	}
	return removeMarked(dir, staging)
}

// markedFiles is the name of the folder with the files in staging, if museion marked it.
func markedFiles(staging string) (name string, ok bool) {
	mark := filepath.Join(staging, stagingMark)
	for path, isType := range map[string]func(fs.FileMode) bool{staging: fs.FileMode.IsDir, mark: fs.FileMode.IsRegular} {
		// A link leads to something that museion did not make.
		if info, err := os.Lstat(path); err != nil || !isType(info.Mode()) {
			return "", false
		}
	}
	data, err := os.ReadFile(mark) // #nosec G304 -- the folder the user chose
	if err != nil {
		return "", false
	}
	name, ok = strings.CutPrefix(strings.TrimSuffix(string(data), "\n"), markText)
	return name, ok && filesName.MatchString(name)
}

// removeFilesOf removes the folder files with what an update stages in it.
func removeFilesOf(files string) error {
	info, err := os.Lstat(files)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // an update was killed while it removed them
	}
	if err == nil && !info.IsDir() {
		return errOthersIn(filepath.Dir(files)) // a link leads to files of the owner
	}
	entries, err := os.ReadDir(files)
	if err != nil {
		return fmt.Errorf("remove the new files: %w", err)
	}
	others := false
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !stagedNames.MatchString(entry.Name()) {
			others = true
			continue
		}
		if err := os.Remove(filepath.Join(files, entry.Name())); err != nil {
			return fmt.Errorf("remove the new files: %w", err)
		}
	}
	if others {
		return errOthersIn(files)
	}
	if err := os.Remove(files); err != nil {
		return fmt.Errorf("remove the new files: %w", err)
	}
	return nil
}

func errOthersIn(folder string) error {
	return fmt.Errorf("%s has files that museion update did not make, so they were left there: move them to a folder"+
		" with another name, also where a compose file has it, and run this again", folder)
}

// removeMarked removes staging, which has only the mark. It first gets another name: a
// kill after the mark is gone would leave a folder that no update removes.
func removeMarked(dir, staging string) error {
	old := filepath.Join(dir, stagingDir+".old-"+rand.Text())
	if err := os.Rename(staging, old); err != nil {
		return fmt.Errorf("remove the folder of the new files: %w", err)
	}
	err := errors.Join(os.Remove(filepath.Join(old, stagingMark)), os.Remove(old))
	if err != nil {
		// Somebody has just put something in it: it goes back to where they know it.
		return fmt.Errorf("remove the folder of the new files: %w", errors.Join(err, os.Rename(old, staging)))
	}
	return nil
}
