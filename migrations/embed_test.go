package migrations

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

var dialects = []string{"sqlite", "postgres", "mysql"}

// The binary must have every file of the folder, with the same content.
func TestFilesMatchFolder(t *testing.T) {
	folder := os.DirFS(".")
	want, err := fs.Glob(folder, "*/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	got, err := fs.Glob(Files, "*/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("embedded %v, want the files of the folder: %v", got, want)
	}
	for _, name := range want {
		file, err := fs.ReadFile(folder, name)
		if err != nil {
			t.Fatal(err)
		}
		if embedded, err := fs.ReadFile(Files, name); err != nil || string(embedded) != string(file) {
			t.Errorf("%s is not embedded as it is: %v", name, err)
		}
	}
}

func TestDialectsHaveSameMigrations(t *testing.T) {
	names := func(dialect string) (out []string) {
		entries, err := fs.ReadDir(Files, dialect)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	want := names(dialects[0])
	for _, dialect := range dialects[1:] {
		if got := names(dialect); !slices.Equal(got, want) {
			t.Errorf("%s has %v, want the same as %s: %v", dialect, got, dialects[0], want)
		}
	}
	for _, name := range want {
		if up, ok := strings.CutSuffix(name, ".up.sql"); ok && !slices.Contains(want, up+".down.sql") {
			t.Errorf("%s has no .down.sql", up)
		}
	}
}
