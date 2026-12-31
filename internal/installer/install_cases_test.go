package installer

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// installCases are the cases of TestInstall, which needs Docker and a build tag.
var installCases = []string{
	"sqlite", driverPostgres, driverMySQL, existingPostgres, "rustfs", "rustfs-folder", "existing-rustfs",
	updatePrefix + "sqlite", updatePrefix + "postgres", updatePrefix + "mysql",
	updatePrefix + "existing-postgres", updatePrefix + "rustfs-folder",
}

// updatePrefix begins the cases that update an installation.
const updatePrefix = "update-"

// CI has a job for each name in its matrix. No other gate runs the cases, so nobody would
// notice one that is missing there.
func TestCIRunsTheInstallCases(t *testing.T) {
	workflow, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	matrices := regexp.MustCompile(`(?m)^\s+case:(\s*\[[^\]]*\]|(?:\s+-\s+[\w-]+)+)`).FindAllStringSubmatch(string(workflow), -1)
	if len(matrices) != 1 || !strings.Contains(string(workflow), "INSTALL_CASE: ${{ matrix.case }}") {
		t.Fatalf("found the matrices %q, want the one of the job install", matrices)
	}
	names := regexp.MustCompile(`\w[\w-]*`).FindAllString(matrices[0][1], -1)
	for _, name := range installCases {
		if !slices.Contains(names, name) {
			t.Errorf("CI does not run the case %s", name)
		}
	}
	for _, name := range names {
		if !slices.Contains(installCases, name) {
			t.Errorf("CI runs the case %s, which TestInstall does not have", name)
		}
	}
}
