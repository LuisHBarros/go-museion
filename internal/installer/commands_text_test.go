package installer

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Owners paste these commands into a terminal. zsh has comments off there: it takes the # as
// an argument, or runs it as a command, and then db=x # why leaves db empty. The release notes
// have their own test, scripts/release-notes_test.sh.
func TestCommandsForOwnersHaveNoComments(t *testing.T) {
	// Commands on these pages that are for developers.
	exceptions := []string{
		"make manual manual-serve   # http://localhost:8080\n",
	}
	comment := regexp.MustCompile(`(?m)(^|\s)#.*$`)
	for _, pages := range []string{
		"README.md",
		"docs/reference/deployment.md",
		"docs/reference/backup.md",
		"manual/content/en/*/*.md",
		"manual/content/es/*/*.md",
		"manual/content/pt/*/*.md",
	} {
		t.Run(pages, func(t *testing.T) {
			files, err := filepath.Glob(filepath.Join("../..", pages))
			if err != nil {
				t.Fatal(err)
			}
			var commands []string
			for _, file := range files {
				commands = append(commands, commandBlocks(t, file)...)
			}
			if len(commands) == 0 {
				t.Fatal("found no commands")
			}
			commands = slices.DeleteFunc(commands, func(c string) bool { return slices.Contains(exceptions, c) })
			for _, c := range comment.FindAllString(strings.Join(commands, "\n"), -1) {
				t.Errorf("the commands have the comment %q; put it in the text", strings.TrimSpace(c))
			}
		})
	}
}

// commandBlocks returns the blocks of shell commands of a page.
func commandBlocks(t *testing.T, file string) []string {
	t.Helper()
	page, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []string
	fence := regexp.MustCompile("(?ms)^[ \t]*```(?:sh|bash|zsh|shell|console)\\b[^\n]*\n(.*?)^[ \t]*```[ \t]*$")
	for _, m := range fence.FindAllStringSubmatch(string(page), -1) {
		blocks = append(blocks, m[1])
	}
	return blocks
}
