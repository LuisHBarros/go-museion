package installer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// maxComposeSize is more than any compose file has. What is larger is not read as one.
const maxComposeSize = 1 << 20

var (
	// takesIn matches the keys that make a compose file read another one.
	takesIn = regexp.MustCompile(`(?m)(?:^|[\s{,\[])["']?(?:extends|include)["']?\s*:`)

	commentLine = regexp.MustCompile(`(?m)^\s*#.*$`)
	quotedText  = regexp.MustCompile(`"(?:[^"\\\n]|\\.)*"|'[^'\n]*'`)
	comment     = regexp.MustCompile(`\s#.*$`)
	keyOrDash   = regexp.MustCompile(`[:\-]\s`)
)

// checkOwnerFile refuses a compose file of the owner that takes in one of the installer
// with extends or include, also through other files. Compose would read the installed one
// there, so it could not say what the new one makes of it.
func (d docker) checkOwnerFile(ctx context.Context, scratch, path string) error {
	text, ok := composeText(path)
	if !ok || !takesIn.MatchString(text) {
		return nil
	}
	if strings.Contains(text, "$") {
		values, err := d.expand(ctx, scratch, map[string]string{"TEXT": text})
		if err != nil {
			return errTakesIn(path, "files that cannot be told")
		}
		text = values["TEXT"]
	}
	// Compose takes a path from the project folder or from the folder of the file, and from
	// a project_directory.
	var search fileSearch
	search.addBase(d.dir)
	search.add(filepath.Dir(path), text)
	for ; len(search.found) > 0; search.found = search.found[1:] {
		file := search.found[0]
		if name := installerFile(d.dir, file); name != "" {
			return errTakesIn(path, name)
		}
		text, ok := composeText(file)
		if !ok || !takesIn.MatchString(text) {
			continue
		}
		if strings.Contains(text, "$") {
			// Its variables can come from another file than .env.
			return errTakesIn(path, file+", which has variables")
		}
		search.add(filepath.Dir(file), text)
	}
	return nil
}

func errTakesIn(path, taken string) error {
	return fmt.Errorf("%s uses extends or include with %s, so docker compose would check the installed files and not the"+
		" new ones: write what it needs into it, or list the file in COMPOSE_FILE, and run this again", path, taken)
}

// composeText is the text of a file without its comments, if it can be a compose file.
func composeText(path string) (text string, ok bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxComposeSize {
		return "", false
	}
	data, err := os.ReadFile(path) // #nosec G304 -- a file that the compose files of the user name
	if err != nil {
		return "", false
	}
	return commentLine.ReplaceAllString(string(data), ""), true
}

// fileSearch finds the files that compose files name. It takes every text that is the path
// of a file as one, so that it needs no YAML: it can find too many, but not too few.
type fileSearch struct {
	names, bases []string
	folders      []os.FileInfo // of the bases
	found        []string      // to look at
	seen         []string
}

// add looks for the files that text names, which is that of a file in the folder dir.
func (s *fileSearch) add(dir, text string) {
	s.names = append(s.names, pathsIn(text)...)
	s.addBase(dir)
	for i := 0; i < len(s.bases); i++ { // a folder that is found is a base too
		for _, name := range s.names {
			path := name
			if !filepath.IsAbs(name) {
				path = filepath.Join(s.bases[i], name)
			}
			s.addPath(path)
		}
	}
}

func (s *fileSearch) addPath(path string) {
	if slices.Contains(s.seen, path) {
		return
	}
	s.seen = append(s.seen, path)
	info, err := os.Stat(path)
	switch {
	case err != nil:
	case info.IsDir():
		s.addBase(path)
	case info.Mode().IsRegular():
		s.found = append(s.found, path)
	}
}

// addBase leaves out a folder that is there already by another path, so that a link to a
// folder around it has an end.
func (s *fileSearch) addBase(dir string) {
	info, err := os.Stat(dir)
	if err == nil && !slices.ContainsFunc(s.folders, func(f os.FileInfo) bool { return os.SameFile(f, info) }) {
		s.bases = append(s.bases, dir)
		s.folders = append(s.folders, info)
	}
}

// pathsIn are the texts in a YAML file that can be paths.
func pathsIn(text string) []string {
	var paths []string
	for _, quoted := range quotedText.FindAllString(text, -1) {
		paths = append(paths, quoted[1:len(quoted)-1])
		if plain, err := strconv.Unquote(quoted); err == nil {
			paths = append(paths, plain)
		}
	}
	for line := range strings.Lines(text) {
		for _, part := range strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune(",[]{}", r) }) {
			// Each word, and all that is after a key or a dash, because a path can have spaces.
			paths = append(paths, strings.FieldsFunc(part, func(r rune) bool { return strings.ContainsRune(" \t\r\n\"'", r) })...)
			part = comment.ReplaceAllString(strings.TrimSpace(part), "")
			paths = append(paths, strings.TrimSpace(part))
			for _, at := range keyOrDash.FindAllStringIndex(part, -1) {
				paths = append(paths, strings.TrimSpace(part[at[1]:]))
			}
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}
