package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	documentStart = regexp.MustCompile(`(?m)^---(?:[ \t\r]|$)`)
	documentEnd   = regexp.MustCompile(`(?m)^\.\.\.[ \t\r]*$`)
	// beforeStart matches what can stand before the first document.
	beforeStart = regexp.MustCompile(`(?m)^(?:[%#].*|\s*)$`)
)

// checkOwnerFile refuses a compose file of the owner that takes in one of the installer
// with extends or include, also through other files. Compose would read the installed one
// there, so it could not say what the new one makes of it.
func (d docker) checkOwnerFile(ctx context.Context, scratch, path string) error {
	taken, err := d.takenIn(ctx, scratch, path)
	if err != nil {
		return errTakesIn(path, "files that docker compose cannot tell")
	}
	search := fileSearch{seen: []string{path}}
	search.add(taken, d.dir, filepath.Dir(path))
	for ; len(search.found) > 0; search.found = search.found[1:] {
		file := search.found[0]
		if name := installerFile(d.dir, file); name != "" {
			return errTakesIn(path, name)
		}
		// Its variables can come from another file than .env, so they stay as they are.
		taken, err := d.takenIn(ctx, scratch, file, "--no-interpolate")
		if err != nil || taken.hasVariable() {
			return errTakesIn(path, file+", which takes in files that docker compose cannot tell")
		}
		search.add(taken, filepath.Dir(file))
	}
	return nil
}

func errTakesIn(path, taken string) error {
	return fmt.Errorf("%s uses extends or include with %s, so docker compose would check the installed files and not the"+
		" new ones: write what it needs into it, or list the file in COMPOSE_FILE, and run this again", path, taken)
}

// takenFiles is what the extends and include of a compose file say.
type takenFiles struct{ files, folders []string }

func (t takenFiles) hasVariable() bool {
	return slices.ContainsFunc(slices.Concat(t.files, t.folders), func(path string) bool {
		return strings.Contains(path, "$")
	})
}

// takenIn asks compose what path says, with it as the data of a field that compose does not
// look into. So it is read as compose reads YAML, but nothing is taken in.
func (d docker) takenIn(ctx context.Context, scratch, path string, flags ...string) (takenFiles, error) {
	text, err := os.ReadFile(path) // #nosec G304 -- a file that the compose files of the user name
	if err != nil {
		return takenFiles{}, fmt.Errorf("read a compose file: %w", err)
	}
	var taken takenFiles
	for _, document := range documents(string(text)) {
		probe := "services: {probe: {image: probe}}\nx-file:\n " + strings.ReplaceAll(document, "\n", "\n ") + "\n"
		out, err := d.probe(ctx, scratch, []byte(probe), flags...)
		if len(flags) == 0 {
			out = strings.ReplaceAll(out, "$$", "$") // as in expand
		}
		var read struct {
			File any `json:"x-file"`
		}
		if err != nil || json.Unmarshal([]byte(out), &read) != nil {
			// Without the message of compose, as in errConfig.
			return takenFiles{}, errors.New("docker compose cannot read a compose file")
		}
		taken.collect(read.File)
	}
	return taken, nil
}

// documents are those of a YAML file, which can stand in another one.
func documents(text string) []string {
	text = documentEnd.ReplaceAllString(strings.TrimPrefix(text, "\ufeff"), "")
	found := documentStart.Split(text, -1)
	if len(found) > 1 && strings.TrimSpace(beforeStart.ReplaceAllString(found[0], "")) == "" {
		found = found[1:]
	}
	return found
}

// collect looks for extends and include wherever they are: in another place than that of
// compose they name no file of the installer.
func (t *takenFiles) collect(value any) {
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			t.collect(item)
		}
	case map[string]any:
		for key, item := range value {
			switch key {
			case "extends":
				if extends, ok := item.(map[string]any); ok {
					t.files = append(t.files, texts(extends["file"])...)
				}
			case "include":
				t.include(item)
			}
			t.collect(item)
		}
	}
}

func (t *takenFiles) include(value any) {
	t.files = append(t.files, texts(value)...)
	items, _ := value.([]any)
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok {
			t.files = append(t.files, texts(entry["path"])...)
			t.folders = append(t.folders, texts(entry["project_directory"])...)
		}
	}
}

// texts are the strings in value, which is one or a list.
func texts(value any) []string {
	if text, ok := value.(string); ok {
		return []string{text}
	}
	var found []string
	items, _ := value.([]any)
	for _, item := range items {
		if text, ok := item.(string); ok {
			found = append(found, text)
		}
	}
	return found
}

// fileSearch finds the files that compose files take in. Compose takes a path from the
// project folder, from the folder of the file or from a project_directory, so it looks in
// all of them.
type fileSearch struct {
	names, folders []string
	found          []string // to look at
	seen           []string
}

func (s *fileSearch) add(taken takenFiles, folders ...string) {
	s.names = append(s.names, taken.files...)
	s.folders = append(s.folders, folders...)
	for _, folder := range taken.folders {
		for _, base := range slices.Clone(s.folders) {
			s.folders = append(s.folders, pathsFrom(base, folder)...)
		}
	}
	slices.Sort(s.folders)
	s.folders = slices.Compact(s.folders)
	for _, folder := range s.folders {
		for _, name := range s.names {
			for _, path := range pathsFrom(folder, name) {
				s.addFile(path)
			}
		}
	}
}

// pathsFrom are the paths that compose can take path as, in a file that is in folder. For
// compose 2.17.0 a ~ is the home folder, also in ~name, which is a name in it. Newer ones
// take ~/ so only in a file that another one takes in, and else as a name.
func pathsFrom(folder, path string) []string {
	if filepath.IsAbs(path) {
		return []string{filepath.Clean(path)}
	}
	paths := []string{filepath.Join(folder, path)}
	if rest, ok := strings.CutPrefix(path, "~"); ok {
		if home, err := os.UserHomeDir(); err == nil { // without one, compose leaves the ~
			paths = append(paths, filepath.Join(home, rest))
		}
	}
	return paths
}

func (s *fileSearch) addFile(path string) {
	if slices.Contains(s.seen, path) {
		return
	}
	s.seen = append(s.seen, path)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		s.found = append(s.found, path)
	}
}
