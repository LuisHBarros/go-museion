package installer

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The owner can write the files of COMPOSE_FILE bare, with ./ or with the whole path. None
// of them has to exist.
func TestStorageFilesWrittenWithPaths(t *testing.T) {
	dir := t.TempDir()
	for name, prefix := range map[string]string{"bare": "", "dot": "./", "absolute": dir + "/"} {
		t.Run(name, func(t *testing.T) {
			base, rustfs, override := prefix+composeFile, prefix+rustfsFile, prefix+overrideFile
			for what, tc := range map[string]struct {
				listed []string
				rustfs bool
				want   []string
			}{
				"kept":                   {[]string{base, rustfs, override}, true, []string{base, rustfs, override}},
				"kept after an override": {[]string{base, override, rustfs}, true, []string{base, rustfs, override}},
				"dropped":                {[]string{base, rustfs, override}, false, []string{base, override}},
				"chosen":                 {[]string{base, override}, true, []string{base, rustfsFile, override}},
			} {
				got := storageFiles(dir, strings.Join(tc.listed, ":"), ":", tc.rustfs)
				if !slices.Equal(got, tc.want) {
					t.Errorf("%s: %q, want %q", what, got, tc.want)
				}
			}
			wantsRustFSFound(t, dir, base+":"+rustfs)
		})
	}
}

// wantsRustFSFound fails unless an installation in dir with COMPOSE_FILE=listed has RustFS.
func wantsRustFSFound(t *testing.T, dir, listed string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, envFile), []byte("COMPOSE_FILE="+listed+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := installedRustFS(t.Context(), envDocker(dir)); err != nil || s.Kind != storageRustFS {
		t.Errorf("RustFS is not found in %q: %q, %v", listed, s.Kind, err)
	}
}

// Compose takes an override by itself, also under its other names, so COMPOSE_FILE has to.
func TestStorageFilesKeepEveryOverride(t *testing.T) {
	names := []string{"compose.override.yml", overrideFile, "docker-compose.override.yml", "docker-compose.override.yaml"}
	for i, name := range names {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			// The later ones are there too: compose takes the first.
			for _, there := range names[i:] {
				if err := os.WriteFile(filepath.Join(dir, there), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			with, without := []string{composeFile, rustfsFile, name}, []string{composeFile, name}
			wantsFiles(t, "with RustFS", storageFiles(dir, "", ":", true), with)
			wantsFiles(t, "without RustFS", storageFiles(dir, "", ":", false), without)
			wantsFiles(t, "listed", storageFiles(dir, strings.Join(without, ":"), ":", true), with)
		})
	}
}

func wantsFiles(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}
