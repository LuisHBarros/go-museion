//go:build linux || darwin

package installer

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
)

// inOwnProcess runs the test again in a process of its own, and is true there. A limit is one
// of the whole process, so here it would also stop what go test writes.
func inOwnProcess(t *testing.T) bool {
	t.Helper()
	const key = "MUSEION_TEST_PROCESS"
	if os.Getenv(key) != "" {
		return true
	}
	name := "^" + strings.ReplaceAll(regexp.QuoteMeta(t.Name()), "/", "$/^") + "$"
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run="+name, "-test.v")
	// The race detector would wait a second at the end of each process.
	cmd.Env = append(os.Environ(), key+"=1", "GORACE=atexit_sleep_ms=0 "+os.Getenv("GORACE"))
	out, err := cmd.CombinedOutput()
	// Without a test of that name, the process ends well too.
	if err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()+" ") {
		// With the mark, go test does not take the lines for its own.
		t.Errorf("%v\n| %s", err, strings.ReplaceAll(string(out), "\n", "\n| "))
	}
	return false
}

// limitFiles makes a write fail that makes a file larger than size, as on a full disk. The
// returned function ends that.
func limitFiles(t *testing.T, size int64) (end func()) {
	t.Helper()
	// Without this, the first such write ends the process.
	signal.Ignore(syscall.SIGXFSZ)
	var before syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
		t.Fatal(err)
	}
	set := func(limit syscall.Rlimit) {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
			t.Fatal(err)
		}
	}
	set(syscall.Rlimit{Cur: uint64(size), Max: before.Max})
	return func() { set(before) }
}

// limitFilesAfterStaging is limitFiles from the first download on, when the new files are
// staged.
func (b *updateBench) limitFilesAfterStaging(t *testing.T, size int64) (end func()) {
	t.Helper()
	end = func() {}
	b.compose.onPull = func(string) error {
		b.compose.onPull = nil
		end = limitFiles(t, size)
		return nil
	}
	return func() { end() }
}

// The new .env is longer than the old one, whose copy is the largest file of the backup. So
// all works until the version is to be switched.
func TestUpdatePutsBackIfItCannotSwitchTheVersion(t *testing.T) {
	for name, tc := range allCases() {
		t.Run(name, func(t *testing.T) {
			if !inOwnProcess(t) {
				return
			}
			b := tc.bench(t)
			b.in.opts.Version = "1.3.0-rc.10"
			b.addToEnv(t, "# "+strings.Repeat("mine ", 2000))
			info, err := os.Stat(filepath.Join(b.dir, envFile))
			if err != nil {
				t.Fatal(err)
			}
			end := b.limitFilesAfterStaging(t, info.Size())
			b.wantsPutBack(t, syscall.EFBIG.Error(), end)
		})
	}
}

// What users write in the old server after the version is switched would be in no backup.
func TestUpdateCannotCopyAComposeFile(t *testing.T) {
	const size = 32 << 10
	for file, start := range map[string]string{composeFile: "SQLite, running", postgresFile: "PostgreSQL, running"} {
		t.Run(file, func(t *testing.T) {
			if !inOwnProcess(t) {
				return
			}
			b := allCases()[start].bench(t)
			files := releaseFiles("new", newImages)
			files[file] = &fstest.MapFile{Data: append(files[file].Data, strings.Repeat("\n", size)...)}
			b.in.opts.Compose = files
			before := b.files(t)
			end := b.limitFilesAfterStaging(t, size)
			err := b.update(t)
			end()
			b.wantsHalfSwitched(t, err)
			if b.compose.runs("server") {
				t.Error("the server runs with half of the new files")
			}
			b.wantsSaid(t, err, syscall.EFBIG.Error())
			b.wantsFinished(t, before)
		})
	}
}
