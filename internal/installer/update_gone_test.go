package installer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goneCase is an update that did not finish, of which somebody deleted a backup by hand.
type goneCase struct {
	// bench returns the names of the backups, the first one first.
	bench     func(t *testing.T) (b *updateBench, backups []string)
	gone      int    // which of them
	installed string // the version in .env
	program   string // the version of the next update
}

func goneCases() map[string]goneCase {
	one := func(t *testing.T) (*updateBench, []string) {
		b := downloadCase{}.bench(t)
		b.unfinished(t, "1.3.0")
		b.setEnv(t, "MUSEION_VERSION", "1.2.3") // the owner went back, and did not start the server
		return b, []string{testUnfinished}
	}
	switched := func(t *testing.T) (*updateBench, []string) {
		b, later := twiceUnfinished(t)
		return b, []string{testUnfinished, later}
	}
	recorded := func(t *testing.T) (*updateBench, []string) {
		b, later := onlyRecorded(t)
		return b, []string{testUnfinished, later}
	}
	three := func(t *testing.T) (*updateBench, []string) {
		b, second := twiceUnfinished(t)
		b.in.opts.Version = "1.5.0"
		return b, []string{testUnfinished, second, b.wantsHalfSwitched(t, b.update(t))}
	}
	return map[string]goneCase{
		"the first of two, the same version":  {switched, 0, "1.4.0", "1.4.0"},
		"the first of two, a newer version":   {switched, 0, "1.4.0", "1.5.0"},
		"the later of two, the same version":  {switched, 1, "1.4.0", "1.4.0"},
		"the later of two, a newer version":   {switched, 1, "1.4.0", "1.5.0"},
		"the middle of three":                 {three, 1, "1.5.0", "1.5.0"},
		"the first of three, a newer version": {three, 0, "1.5.0", "1.6.0"},
		// The version in .env is still that of the first update.
		"the first, the later only recorded, the older program": {recorded, 0, "1.3.0", "1.3.0"},
		"the first, the later only recorded, the newer program": {recorded, 0, "1.3.0", "1.4.0"},
		"the later, only recorded, the older program":           {recorded, 1, "1.3.0", "1.3.0"},
		"the later, only recorded, the newer program":           {recorded, 1, "1.3.0", "1.4.0"},
		// Nobody can see whether the only record hides an earlier one.
		"the only one, after the owner went back": {one, 0, "1.2.3", "1.3.0"},
		"the only one, with the old program":      {one, 0, "1.2.3", "1.2.3"},
	}
}

// Without one of the backups nobody knows which one is from before all changes, or whether an
// earlier update did not finish either.
func TestUpdateStopsIfABackupIsGone(t *testing.T) {
	for name, tc := range goneCases() {
		t.Run(name, func(t *testing.T) {
			for what, replace := range map[string]func(path string) error{
				"nothing": func(string) error { return nil },
				"a file":  func(path string) error { return os.WriteFile(path, []byte("mine"), 0o600) },
			} {
				b, backups := tc.bench(t)
				path := filepath.Join(b.dir, testBackupsName, backups[tc.gone])
				if err := errors.Join(os.RemoveAll(path), replace(path)); err != nil {
					t.Fatal(err)
				}
				b.in.opts.Version = tc.program
				b.stopsWithout(t, path, what)
				b.goesOnOnceHealthy(t, tc)
			}
		})
	}
}

// stopsWithout fails unless the update refuses and names path, where there is now something
// else, and changes nothing.
func (b *updateBench) stopsWithout(t *testing.T, path, now string) {
	t.Helper()
	b.docker.calls, b.questions.confirmed, b.compose.sick = nil, nil, nil
	before, states := b.files(t), b.compose.states()
	err := b.update(t)
	switch {
	case err == nil || errors.Is(err, ErrCancelled):
		t.Errorf("with %s at %s: update = %v and said %q, want a refusal", now, path, err, b.out)
	case !strings.Contains(strings.ReplaceAll(err.Error(), path+"/", ""), path):
		t.Errorf("with %s at %s: update = %q, want the whole path in it", now, path, err)
	}
	if len(b.questions.confirmed) > 0 {
		t.Errorf("with %s at %s: asked to confirm %q", now, path, b.questions.confirmed)
	}
	b.wantsUntouched(t, before)
	b.wantsSameContainers(t, states)
}

// goesOnOnceHealthy fails if the backup matters when the server runs the version in .env: then
// no update is unfinished.
func (b *updateBench) goesOnOnceHealthy(t *testing.T, tc goneCase) {
	t.Helper()
	b.setEnv(t, "MUSEION_VERSION", tc.installed) // if the update above changed it
	serverIs(testImage+":"+tc.installed, stateRunning, "healthy")(t, b)
	b.out.Reset()
	before := b.files(t)
	err := b.update(t)
	if tc.program != tc.installed {
		b.wantsUpdated(t, err, before)
		return
	}
	if err != nil || !strings.Contains(b.out.String(), "already has version "+tc.installed) {
		t.Errorf("with a healthy server: update = %v and said %q, want that there is nothing to do", err, b.out)
	}
}
