package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// After an update that stopped halfway, .env can have the version of the installer already,
// beside the compose files of the old one. Only update finishes that, or goes back.
func TestInstallPointsToAnUnfinishedUpdate(t *testing.T) {
	unfinished := func(program string, prepare func(*testing.T, *updateBench)) func(*testing.T) *updateBench {
		return func(t *testing.T) *updateBench {
			b := downloadCase{}.bench(t)
			b.unfinished(t, "1.3.0")
			prepare(t, b)
			b.in.opts.Version = program
			return b
		}
	}
	asItIs := func(*testing.T, *updateBench) {}
	for name, bench := range map[string]func(*testing.T) *updateBench{
		"the same version":              unfinished("1.3.0", asItIs),
		"an older program":              unfinished("1.2.3", asItIs),
		"a development build":           unfinished("edge", asItIs),
		"the new server is not healthy": unfinished("1.3.0", serverIs(testNewImage, stateRunning, "unhealthy")),
		"the owner started the old one": unfinished("1.3.0", serverIs(testOldImage, stateRunning, "healthy")),
		"the owner took it down":        unfinished("1.3.0", takenDown),
		"a newer one only recorded": func(t *testing.T) *updateBench {
			b, _ := onlyRecorded(t)
			b.in.opts.Version = "1.3.0"
			return b
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := bench(t)
			b.installStops(t, b.dir, "1.2.3", "1.3.0", "museion update")
		})
	}
	t.Run("its backup is gone", func(t *testing.T) {
		b := unfinished("1.3.0", asItIs)(t)
		backup := filepath.Join(b.dir, testBackupsName, testUnfinished)
		if err := os.RemoveAll(backup); err != nil {
			t.Fatal(err)
		}
		b.installStops(t, backup, "museion update")
	})
	t.Run("its record cannot be read", func(t *testing.T) {
		b := unfinished("1.3.0", asItIs)(t)
		b.addFiles(t, map[string]string{testRecordName: "{"})
		b.installStops(t, testRecordName, "museion update")
	})
	// This looks the same as an earlier unfinished update that only the lost backup names. So the
	// owner, who knows, starts the server.
	t.Run("the owner went back, and the backup is gone", func(t *testing.T) {
		b := unfinished("1.2.3", asItIs)(t)
		b.setEnv(t, "MUSEION_VERSION", "1.2.3")
		backup := filepath.Join(b.dir, testBackupsName, testUnfinished)
		if err := os.RemoveAll(backup); err != nil {
			t.Fatal(err)
		}
		b.installStops(t, backup, "museion update", "docker compose up -d", b.dir)
	})

	// A record alone is no reason to stop.
	for name, prepare := range map[string]func(*testing.T, *updateBench){
		"the update finished": serverIs(testNewImage, stateRunning, "healthy"),
		"the owner went back": func(t *testing.T, b *updateBench) { b.setEnv(t, "MUSEION_VERSION", "1.2.3") },
		"the owner went back, and started the server without the backup": func(t *testing.T, b *updateBench) {
			b.setEnv(t, "MUSEION_VERSION", "1.2.3")
			serverIs(testOldImage, stateRunning, "healthy")(t, b)
			if err := os.RemoveAll(filepath.Join(b.dir, testBackupsName, testUnfinished)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		b := unfinished("1.3.0", prepare)(t)
		b.in.opts.Version = b.env(t, "MUSEION_VERSION")
		b.server.needsSetup = false
		record := b.contents(t, []string{testRecordName})[0]
		if err := b.run(t); err != nil {
			t.Errorf("%s: run = %v, want that it continues", name, err)
		}
		b.wants(t, "compose up -d", 1, "GET /setup", 1)
		if after := b.contents(t, []string{testRecordName})[0]; after != record {
			t.Errorf("%s: the record is now %q, want %q", name, after, record)
		}
	}
}

// installStops fails unless the installer refuses with all of want in its error, and changes
// nothing.
func (b *updateBench) installStops(t *testing.T, want ...string) {
	t.Helper()
	b.server.needsSetup = false
	b.docker.calls = nil
	before, states := b.files(t), b.compose.states()
	err := b.run(t)
	if err == nil {
		t.Fatal("the installer continued, want that it stops")
	}
	for _, text := range want {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("run = %q, want %q in it", err, text)
		}
	}
	if strings.Contains(err.Error(), "run the installer again") {
		t.Errorf("run = %q, and the installer would only say the same again", err)
	}
	b.wantsUntouched(t, before)
	b.wantsSameContainers(t, states)
}
