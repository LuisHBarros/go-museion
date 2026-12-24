package migrate

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"go-museion/internal/platform/db"
)

// migration is one pair of files. up and down are their paths; down may be empty.
type migration struct {
	version  int64
	name     string
	up, down string
}

// load reads the NNNN_name.up.sql and NNNN_name.down.sql pairs in the folder of the
// dialect, sorted by version.
func load(files fs.FS, dialect db.Dialect) ([]migration, error) {
	paths, err := fs.Glob(files, path.Join(string(dialect), "*.sql"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no migrations in %s", dialect)
	}
	byVersion := map[int64]*migration{}
	for _, file := range paths {
		if err := addFile(byVersion, file); err != nil {
			return nil, err
		}
	}
	out := make([]migration, 0, len(byVersion))
	for _, m := range byVersion {
		if m.up == "" {
			return nil, fmt.Errorf("%s: missing .up.sql", m.name)
		}
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b migration) int { return int(a.version - b.version) })
	return out, nil
}

// addFile adds one file to the migration with its version.
func addFile(byVersion map[int64]*migration, file string) error {
	base := path.Base(file)
	name, isUp := strings.CutSuffix(base, ".up.sql")
	if !isUp {
		var isDown bool
		if name, isDown = strings.CutSuffix(base, ".down.sql"); !isDown {
			return fmt.Errorf("%s: want NNNN_name.up.sql or .down.sql", file)
		}
	}
	prefix, _, _ := strings.Cut(name, "_")
	version, err := strconv.ParseInt(prefix, 10, 64)
	if err != nil {
		return fmt.Errorf("%s: name must start with a number", file)
	}
	m := byVersion[version]
	if m == nil {
		m = &migration{version: version, name: name}
		byVersion[version] = m
	}
	if m.name != name {
		return fmt.Errorf("%s: %s has the same number", file, m.name)
	}
	if isUp {
		m.up = file
	} else {
		m.down = file
	}
	return nil
}
