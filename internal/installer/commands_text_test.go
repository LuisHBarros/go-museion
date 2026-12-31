package installer

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Owners paste these commands into a terminal. zsh has comments off there: it takes the # as
// an argument, or runs it as a command, and then db=x # why leaves db empty. The release notes
// have their own test, scripts/release-notes_test.sh.
func TestCommandsForOwnersHaveNoComments(t *testing.T) {
	for _, text := range []struct {
		file, heading string
		blocks        int
	}{
		{"README.md", "## Quick start", 1},
		{"docs/reference/deployment.md", "### With museion update", 1},
		{"docs/reference/deployment.md", "### Go back with the backup of an update", 5},
		{"manual/content/en/manual/upgrades.md", "## With the installer", 1},
		{"manual/content/es/manual/upgrades.md", "## Con el instalador", 1},
		{"manual/content/pt/manual/upgrades.md", "## Com o instalador", 1},
	} {
		t.Run(text.file+" "+text.heading, func(t *testing.T) {
			commands := commandBlocks(t, text.file, text.heading)
			if len(commands) != text.blocks {
				t.Fatalf("found %d blocks of commands, want %d", len(commands), text.blocks)
			}
			comment := regexp.MustCompile(`(?m)(^|\s)#.*$`)
			for _, c := range comment.FindAllString(strings.Join(commands, "\n"), -1) {
				t.Errorf("the commands have the comment %q; put it in the text", strings.TrimSpace(c))
			}
		})
	}
}

// commandBlocks returns the blocks of shell commands below a heading of a file of the
// repository, up to the next heading or the steps for an installation by hand.
func commandBlocks(t *testing.T, file, heading string) []string {
	t.Helper()
	page, err := os.ReadFile(filepath.Join("../..", file))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(page), "\n"+heading+"\n")
	if !found {
		t.Fatalf("%s has no heading %q", file, heading)
	}
	section, _, _ = strings.Cut(section, "\n##")
	section, _, _ = strings.Cut(section, "\nTo do it by hand")
	var blocks []string
	for _, m := range regexp.MustCompile("(?ms)^```sh\n(.*?)^```$").FindAllStringSubmatch(section, -1) {
		blocks = append(blocks, m[1])
	}
	return blocks
}
