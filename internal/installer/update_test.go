package installer

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	// What an update may have in the folder while it runs.
	testLockName    = ".museion-update.lock"
	testStagingName = ".museion-update"

	testManualSteps = readme + "/deployment.md#upgrades"
)

// fakeUpdateQuestions gives dir as the folder, unless leave is set, and answers the
// confirmation with confirm.
type fakeUpdateQuestions struct {
	dir       string
	leave     bool
	confirm   func() error
	confirmed [][3]string // the folder and both versions of each confirmation
}

func (f *fakeUpdateQuestions) updateFolder(_ context.Context, dir *string) error {
	if f.leave {
		return ErrCancelled
	}
	*dir = f.dir
	return nil
}

func (f *fakeUpdateQuestions) confirmUpdate(_ context.Context, dir, from, to string) error {
	f.confirmed = append(f.confirmed, [3]string{dir, from, to})
	return f.confirm()
}

// updateBench is a bench whose folder has an installation of version from, and whose
// binary has version to. The user confirms nothing.
type updateBench struct {
	*bench
	questions *fakeUpdateQuestions
}

func newUpdateBench(t *testing.T, from, to string) *updateBench {
	t.Helper()
	b := newBench(t)
	b.existing(t)
	b.setEnv(t, "MUSEION_VERSION", from)
	b.in.opts.Version = to
	q := &fakeUpdateQuestions{dir: b.dir, confirm: func() error { return ErrCancelled }}
	b.in.askUpdate = q
	return &updateBench{bench: b, questions: q}
}

func (b *bench) setEnv(t *testing.T, key, value string) {
	t.Helper()
	if err := setEnv(b.dir, map[string]string{key: value}); err != nil {
		t.Fatal(err)
	}
}

func (b *updateBench) update(t *testing.T) error {
	t.Helper()
	err := b.in.update(t.Context())
	b.noSecrets(t, err)
	for _, key := range []string{"SETUP_TOKEN", "DB_PASSWORD"} {
		env, readErr := os.ReadFile(filepath.Join(b.dir, envFile))
		secret := envValue(string(env), key)
		if readErr == nil && secret != "" && strings.Contains(b.said(err), secret) {
			t.Errorf("the output has the %s", key)
		}
	}
	return err
}

// said is all that the user reads.
func (b *updateBench) said(err error) string {
	if err == nil {
		return b.out.String()
	}
	return b.out.String() + err.Error()
}

// files has the mode and content of all that is in the parent of the installation folder,
// but for the names in ignored, which are in the installation folder.
func (b *updateBench) files(t *testing.T, ignored ...string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(filepath.Dir(b.dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if filepath.Dir(path) == b.dir && slices.Contains(ignored, d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		found[path], err = modeAndContent(path, d)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func modeAndContent(path string, d fs.DirEntry) (string, error) {
	info, err := d.Info()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return info.Mode().String(), nil
	}
	data, err := os.ReadFile(path)
	return info.Mode().String() + " " + string(data), err
}

// wantsUntouched fails if the files are not those of before, or if docker was told to
// change something.
func (b *updateBench) wantsUntouched(t *testing.T, before map[string]string, ignored ...string) {
	t.Helper()
	if after := b.files(t, ignored...); !maps.Equal(before, after) {
		t.Errorf("the files changed:\n%q\nwant\n%q", after, before)
	}
	for _, call := range b.docker.calls {
		if changesDocker(call) {
			t.Errorf("ran docker %s", call)
		}
	}
}

// changesDocker reports whether a docker command does more than look.
func changesDocker(call string) bool {
	words := strings.Fields(call)
	if slices.Contains(words, "--help") {
		return false
	}
	return slices.ContainsFunc(words, func(word string) bool {
		return slices.Contains([]string{
			"up", "down", "start", "stop", "restart", "kill", "rm", "create", "run", "exec", "cp", "pull", "tag",
		}, word)
	})
}

type refusalCase struct {
	name     string
	from, to string
	prepare  func(t *testing.T, b *updateBench)
	want     []string // in the error
	check    func(t *testing.T, err error)
}

func (tt refusalCase) run(t *testing.T) {
	b := newUpdateBench(t, tt.from, tt.to)
	if tt.prepare != nil {
		tt.prepare(t, b)
	}
	before := b.files(t)
	err := b.update(t)
	if err == nil || errors.Is(err, ErrCancelled) {
		t.Fatalf("update = %v, want a refusal", err)
	}
	for _, want := range tt.want {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("update = %q, want %q in it", err, want)
		}
	}
	if tt.check != nil {
		tt.check(t, err)
	}
	if len(b.questions.confirmed) > 0 {
		t.Errorf("asked to confirm %q", b.questions.confirmed)
	}
	b.wantsUntouched(t, before)
}

func TestUpdateRefusesOtherFolders(t *testing.T) {
	// remake makes the folder hold only the files.
	remake := func(files map[string]string) func(*testing.T, *updateBench) {
		return func(t *testing.T, b *updateBench) {
			t.Helper()
			if err := errors.Join(os.RemoveAll(b.dir), os.Mkdir(b.dir, 0o700)); err != nil {
				t.Fatal(err)
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(b.dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, tt := range []refusalCase{
		{name: "set up by hand", prepare: remake(map[string]string{
			composeFile: "services: {}\n", envFile: "MUSEION_VERSION=1.2.3\n",
		})},
		{name: "without .env", prepare: remake(map[string]string{composeFile: "services: {}\n"})},
		{name: "empty", prepare: remake(nil)},
		{name: "missing", prepare: func(t *testing.T, b *updateBench) {
			if err := os.RemoveAll(b.dir); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		tt.from, tt.to = "1.2.3", "1.3.0"
		tt.want = []string{testManualSteps}
		t.Run(tt.name, tt.run)
	}
}

func TestUpdateRefusesVersions(t *testing.T) {
	for _, tt := range []refusalCase{
		{name: "installed latest", from: "latest", to: "1.3.0", want: []string{"latest", testManualSteps}},
		{name: "installed edge", from: "edge", to: "1.3.0", want: []string{"edge", testManualSteps}},
		{name: "installed minor", from: "1.4", to: "1.5.0", want: []string{"1.4", testManualSteps}},
		{name: "installed unknown", from: "", to: "1.3.0", want: []string{"MUSEION_VERSION", testManualSteps}},
		{name: "development build", from: "1.2.3", to: "edge", want: []string{"edge", testManualSteps}},
		{name: "both edge", from: "edge", to: "edge", want: []string{"edge", testManualSteps}},
		{name: "downgrade", from: "1.10.0", to: "1.9.0", want: []string{"1.10.0", "1.9.0"}},
		{name: "downgrade to a pre-release", from: "1.3.0", to: "1.3.0-rc.1", want: []string{"1.3.0-rc.1"}},
	} {
		t.Run(tt.name, tt.run)
	}
}

func TestUpdateWithoutDocker(t *testing.T) {
	refusalCase{
		from: "1.2.3", to: "1.3.0", want: []string{"docker does not answer", "boom"},
		prepare: func(_ *testing.T, b *updateBench) { b.docker.errors["version"] = errors.New("boom") },
	}.run(t)
}

// Whether this is an error is not what matters here: nothing is left to do.
func TestUpdateSameVersion(t *testing.T) {
	for _, version := range []string{"1.2.3", "1.3.0-rc.1"} {
		t.Run(version, func(t *testing.T) {
			b := newUpdateBench(t, version, version)
			before := b.files(t)
			err := b.update(t)
			if said := b.said(err); errors.Is(err, ErrCancelled) ||
				!strings.Contains(said, "already") || !strings.Contains(said, version) {
				t.Errorf("said %q, want that the installation already has %s", said, version)
			}
			if len(b.questions.confirmed) > 0 {
				t.Errorf("asked to confirm %q", b.questions.confirmed)
			}
			b.wantsUntouched(t, before)
		})
	}
}

// addToEnv adds a line that somebody wrote by hand. The last line of a key wins.
func (b *updateBench) addToEnv(t *testing.T, line string) {
	t.Helper()
	path := filepath.Join(b.dir, envFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, line+"\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Compose reads all of these as 1.2.3.
func TestUpdateSameVersionWrittenByHand(t *testing.T) {
	for _, written := range []string{`"1.2.3"`, `'1.2.3'`, ` "1.2.3" `, `"1.2.3" # pinned`, `1.2.3 # pinned`} {
		t.Run(written, func(t *testing.T) {
			b := newUpdateBench(t, "1.0.0", "1.2.3")
			b.addToEnv(t, "MUSEION_VERSION="+written)
			before := b.files(t)
			if err := b.update(t); err != nil || !strings.Contains(b.said(err), "already has version 1.2.3") {
				t.Errorf("update = %v and said %q, want that the installation already has 1.2.3", err, b.out)
			}
			b.wantsUntouched(t, before)
		})
	}
}

// What docker knows as "before" must be found, or the update refused.
func TestUpdateRefusesProjectWrittenByHand(t *testing.T) {
	for written, want := range map[string]string{
		`"before"`:         `"before"`,
		`'before'`:         `"before"`,
		`"before" # moved`: `"before"`,
		`before # moved`:   `"before"`,
		`${NAME:-before}`:  "COMPOSE_PROJECT_NAME",
		`"before`:          "COMPOSE_PROJECT_NAME",
	} {
		t.Run(written, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{want, testManualSteps},
				prepare: func(t *testing.T, b *updateBench) {
					b.runsProject(t, projectCases()[0].file(t, b.bench))
					b.addToEnv(t, "COMPOSE_PROJECT_NAME="+written)
				},
			}.run(t)
		})
	}
}

// runsProject makes docker know the project of the installation by file. Its name is that
// of .env, not that of the folder.
func (b *updateBench) runsProject(t *testing.T, file string) {
	t.Helper()
	b.setEnv(t, "COMPOSE_PROJECT_NAME", "before")
	b.docker.outputs["compose ls"] = composeLS(t, "before", file, filepath.Join(filepath.Dir(file), postgresFile))
}

func TestUpdateRefusesProjectOfAnotherFolder(t *testing.T) {
	for _, tt := range projectCases() {
		if !tt.refused {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			var theirs string
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{`"before"`, testManualSteps},
				prepare: func(t *testing.T, b *updateBench) {
					file := tt.file(t, b.bench)
					theirs = filepath.Dir(file)
					b.runsProject(t, file)
				},
				check: func(t *testing.T, err error) {
					if !strings.Contains(err.Error(), theirs) {
						t.Errorf("update = %q, want the other folder %s in it", err, theirs)
					}
				},
			}.run(t)
		})
	}
}

func TestUpdateGoesOnWithItsOwnProject(t *testing.T) {
	for _, tt := range projectCases() {
		if tt.refused {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			b := newUpdateBench(t, "1.2.3", "1.3.0")
			b.runsProject(t, tt.file(t, b.bench))
			if err := b.update(t); !errors.Is(err, ErrCancelled) || len(b.questions.confirmed) != 1 {
				t.Errorf("update = %v after the confirmations %q, want one", err, b.questions.confirmed)
			}
		})
	}
}

func TestUpdateChangesNothingUntilConfirmed(t *testing.T) {
	for _, versions := range [][2]string{{"1.2.3", "1.3.0"}, {"1.9.0", "1.10.0"}, {"1.3.0-rc.1", "1.3.0"}} {
		from, to := versions[0], versions[1]
		t.Run(from+" to "+to, func(t *testing.T) {
			b := newUpdateBench(t, from, to)
			before := b.files(t)
			b.questions.confirm = func() error {
				b.wantsUntouched(t, before, testLockName, testStagingName)
				return ErrCancelled
			}
			if err := b.update(t); !errors.Is(err, ErrCancelled) {
				t.Errorf("update = %v, want ErrCancelled", err)
			}
			if want := [][3]string{{b.dir, from, to}}; !slices.Equal(b.questions.confirmed, want) {
				t.Errorf("asked to confirm %q, want %q", b.questions.confirmed, want)
			}
			b.wantsUntouched(t, before)
		})
	}
}

func TestUpdateLeftAtTheFolder(t *testing.T) {
	b := newUpdateBench(t, "1.2.3", "1.3.0")
	b.questions.leave = true
	before := b.files(t)
	if err := b.update(t); !errors.Is(err, ErrCancelled) {
		t.Errorf("update = %v, want ErrCancelled", err)
	}
	b.wantsUntouched(t, before)
}

// Without an error the user believes that the new version runs.
func TestUpdateSucceedsOnlyIfItStartedTheServer(t *testing.T) {
	b := newUpdateBench(t, "1.2.3", "1.3.0")
	b.questions.confirm = func() error { return nil }
	err := b.update(t)
	if len(b.questions.confirmed) != 1 {
		t.Fatalf("update = %v after the confirmations %q, want one", err, b.questions.confirmed)
	}
	if errors.Is(err, ErrCancelled) || err == nil && b.docker.count("compose up -d") == 0 {
		t.Errorf("update = %v after docker %q", err, b.docker.calls)
	}
}

func TestUpdateOneAtATime(t *testing.T) {
	first := newUpdateBench(t, "1.2.3", "1.3.0")
	second := newUpdateBench(t, "1.2.3", "1.3.0")
	second.questions.dir = first.dir
	first.questions.confirm = func() error {
		// Twice, as the refused one must not take the lock away from the first.
		for range 2 {
			err := second.update(t)
			if err == nil || !strings.Contains(err.Error(), "another update") {
				t.Errorf("the second update = %v, want that another update runs", err)
			}
		}
		if len(second.questions.confirmed) > 0 {
			t.Error("the second update asked to confirm")
		}
		return ErrCancelled
	}
	before := first.files(t)
	if err := first.update(t); !errors.Is(err, ErrCancelled) || len(first.questions.confirmed) != 1 {
		t.Fatalf("the first update = %v after the confirmations %q, want one", err, first.questions.confirmed)
	}
	first.wantsUntouched(t, before)

	// The first one has ended.
	if err := second.update(t); !errors.Is(err, ErrCancelled) || len(second.questions.confirmed) != 1 {
		t.Errorf("the next update = %v after the confirmations %q, want one", err, second.questions.confirmed)
	}
}

func TestFormUpdateFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	installation := func(name string) string {
		dir := filepath.Join(home, name)
		if err := writeFiles(newBench(t).in.opts.Compose, answers{Dir: dir}, generated{Version: "1.2.3"}); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	usual, other := installation("museion"), installation("books")
	for name, tc := range map[string]struct{ typed, want string }{
		"the usual folder": {"", usual},
		"another folder":   {other, other},
		"in the home":      {"~/books", other},
	} {
		t.Run(name, func(t *testing.T) {
			f, out := realForm(strings.NewReader(tc.typed + "\n"))
			var dir string
			if err := f.updateFolder(t.Context(), &dir); err != nil || dir != tc.want {
				t.Errorf("updateFolder = %q, %v; want %q", dir, err, tc.want)
			}
			if !strings.Contains(out.String(), "[~/museion]") {
				t.Errorf("the usual folder is not read out:\n%s", out)
			}
		})
	}
}

func TestFormConfirmUpdate(t *testing.T) {
	for name, tc := range map[string]struct {
		typed string
		want  error
	}{
		"yes":            {"y\n", nil},
		"no":             {"n\n", ErrCancelled},
		"the input ends": {"", errNoTerminal},
	} {
		t.Run(name, func(t *testing.T) {
			f, out := realForm(strings.NewReader(tc.typed))
			if err := f.confirmUpdate(t.Context(), "/srv/museion", "1.2.3", "1.3.0"); !errors.Is(err, tc.want) {
				t.Errorf("confirmUpdate = %v, want %v", err, tc.want)
			}
			for _, shown := range []string{"/srv/museion", "1.2.3", "1.3.0"} {
				if !strings.Contains(out.String(), shown) {
					t.Errorf("%q is not shown:\n%s", shown, out)
				}
			}
		})
	}
}

// Update itself, with the real questions. The input of a test is empty, so it ends at
// the folder, before docker.
func TestUpdateNeedsATerminal(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, tc := range map[string]struct {
		ctx        context.Context
		accessible string
		want       error
	}{
		"not a terminal":  {t.Context(), "", errNoTerminal},
		"accessible":      {t.Context(), "1", errNoTerminal},
		"after a Ctrl+C":  {cancelled, "", ErrCancelled},
		"accessible, too": {cancelled, "1", ErrCancelled},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ACCESSIBLE", tc.accessible)
			t.Setenv("TERM", "xterm")
			t.Setenv("HOME", t.TempDir())
			var out bytes.Buffer
			if err := Update(tc.ctx, Options{Version: "1.3.0", Out: &out}); !errors.Is(err, tc.want) {
				t.Errorf("Update = %v, want %v", err, tc.want)
			}
		})
	}
}
