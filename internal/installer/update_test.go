package installer

import (
	"bytes"
	"context"
	"encoding/json"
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

	testImage = "ghcr.io/luishbarros/go-museion"

	testManualSteps = readme + "/deployment.md#upgrades"
)

// fakeUpdateQuestions gives dir as the folder, unless leave is set, and answers the
// confirmations with confirm and hasBackup.
type fakeUpdateQuestions struct {
	dir       string
	leave     bool
	confirm   func() error
	confirmed [][3]string // the folder and both versions of each confirmation
	hasBackup error
	asked     int // how often it was asked about a backup
	// showConfig answers confirmShowConfig, and shown are the folders it was asked for.
	showConfig func() (bool, error)
	shown      []string
}

func (f *fakeUpdateQuestions) confirmShowConfig(_ context.Context, dir string) (bool, error) {
	f.shown = append(f.shown, dir)
	return f.showConfig()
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

func (f *fakeUpdateQuestions) confirmBackup(context.Context) error {
	f.asked++
	return f.hasBackup
}

// updateBench is a bench whose folder has an installation of version from, and whose
// binary has version to and the files of a newer release. The user confirms nothing.
type updateBench struct {
	*bench
	questions *fakeUpdateQuestions
	compose   *fakeCompose
}

func newUpdateBench(t *testing.T, from, to string) *updateBench {
	t.Helper()
	b := &updateBench{bench: newBench(t), compose: &fakeCompose{fakeContainers: newFakeContainers(t)}}
	b.docker.other, b.docker.onStream = b.compose.docker, b.compose.stream
	delete(b.docker.outputs, "compose ps") // fakeContainers answers
	b.installs(t, from, func(*answers) {})
	b.in.opts.Version = to
	b.in.opts.Compose = releaseFiles("new", newImages)
	b.questions = &fakeUpdateQuestions{
		dir: b.dir, confirm: func() error { return ErrCancelled }, hasBackup: ErrCancelled,
		showConfig: func() (bool, error) { return false, nil },
	}
	b.in.askUpdate = b.questions
	return b
}

// installs makes the folder hold an installation of version from, with the compose files
// of an older release and the answers as change leaves them.
func (b *updateBench) installs(t *testing.T, from string, change func(*answers)) {
	t.Helper()
	change(&b.answers)
	compose := b.in.opts.Compose
	b.in.opts.Compose = releaseFiles("old", oldImages)
	b.existing(t)
	b.in.opts.Compose = compose
	b.setEnv(t, "MUSEION_VERSION", from)
	b.compose.runAll(b.project(t))
}

func (b *bench) setEnv(t *testing.T, key, value string) {
	t.Helper()
	if err := setEnv(b.dir, map[string]string{key: value}); err != nil {
		t.Fatal(err)
	}
}

func (b *updateBench) update(t *testing.T) error {
	t.Helper()
	return b.updateWith(t.Context(), t)
}

func (b *updateBench) updateWith(ctx context.Context, t *testing.T) error {
	t.Helper()
	err := b.in.update(ctx)
	b.noSecrets(t, err)
	b.wantsNothingLost(t)
	said := b.said(err) + strings.Join(b.docker.calls, "\n")
	for _, key := range []string{"SETUP_TOKEN", "DB_PASSWORD"} {
		env, readErr := os.ReadFile(filepath.Join(b.dir, envFile))
		secret := envValue(string(env), key)
		if readErr == nil && secret != "" && strings.Contains(said, secret) {
			t.Errorf("the output or an argument of docker has the %s", key)
		}
	}
	return err
}

// composeReads is what `compose config` answers for the installation, instead of what
// fakeCompose reads in its files.
func (b *updateBench) composeReads(t *testing.T, project, image string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"name": project,
		"services": map[string]any{"server": map[string]any{
			"image": image, "environment": map[string]string{"SETUP_TOKEN": "SETUPTOKEN234567"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	b.docker.outputs["compose config"] = string(data)
}

// said is all that the user reads.
func (b *updateBench) said(err error) string {
	if err == nil {
		return b.out.String()
	}
	return b.out.String() + err.Error()
}

// files has the mode and content of all that is in the parent of the installation folder,
// but for those that match a pattern in ignored, which are in the installation folder. The
// record of an update is never ignored: the next update goes by it.
func (b *updateBench) files(t *testing.T, ignored ...string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(filepath.Dir(b.dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if filepath.Dir(path) == b.dir && d.Name() != testRecordName && slices.ContainsFunc(ignored, func(pattern string) bool {
			ok, _ := filepath.Match(pattern, d.Name()) // the patterns are good
			return ok
		}) {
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
	b.wantsOnlyDownloads(t, before, ignored...)
	for _, call := range b.docker.calls {
		if isPull(call) {
			t.Errorf("ran docker %s", call)
		}
	}
}

// wantsOnlyDownloads is wantsUntouched, but docker may have been told to pull images.
func (b *updateBench) wantsOnlyDownloads(t *testing.T, before map[string]string, ignored ...string) {
	t.Helper()
	if after := b.files(t, ignored...); !maps.Equal(before, after) {
		t.Errorf("the files changed:\n%q\nwant\n%q", after, before)
	}
	for _, call := range b.docker.calls {
		if changesDocker(call) && !isPull(call) {
			t.Errorf("ran docker %s", call)
		}
	}
}

func isPull(call string) bool {
	words := strings.Fields(call)
	return slices.Contains(words, "pull") && !slices.Contains(words, "--help")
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
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
			// An update to that version that did not finish changes nothing about it.
			tt.prepare = func(t *testing.T, b *updateBench) { b.unfinished(t, tt.from) }
			tt.run(t)
		})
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
func (b *bench) addToEnv(t *testing.T, line string) {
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

// byHandLines are ways to write KEY=value in .env that compose 5.8.1 reads as value.
func byHandLines(key, value string) []string {
	return []string{
		key + `="` + value + `"`,
		key + `='` + value + `' # a comment`,
		key + "=" + value + " # a comment",
		"export " + key + "=" + value,
		key + " = " + value,
		key + ": " + value,
		"OTHER=" + value + "\n" + key + "=${OTHER}",
	}
}

func TestUpdateComparesVersionWrittenByHand(t *testing.T) {
	for _, line := range byHandLines("MUSEION_VERSION", "1.2.3") {
		t.Run(line, func(t *testing.T) {
			b := newUpdateBench(t, "1.0.0", "1.2.3")
			b.addToEnv(t, line)
			b.composeReads(t, "museion", testImage+":1.2.3")
			before := b.files(t)
			if err := b.update(t); err != nil || !strings.Contains(b.said(err), "already has version 1.2.3") {
				t.Errorf("update = %v and said %q, want that the installation already has 1.2.3", err, b.out)
			}
			b.in.opts.Version = "1.1.0"
			if err := b.update(t); err == nil || !strings.Contains(err.Error(), "1.2.3") {
				t.Errorf("update = %v, want that it refuses to go back from 1.2.3", err)
			}
			b.wantsUntouched(t, before)
		})
	}
}

// Docker knows the project "before", which is not the name of the folder.
func TestUpdateRefusesProjectWrittenByHand(t *testing.T) {
	for _, line := range byHandLines("COMPOSE_PROJECT_NAME", "before") {
		t.Run(line, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{`"before"`, testManualSteps},
				prepare: func(t *testing.T, b *updateBench) {
					b.runsProject(t, projectCases()[0].file(t, b.bench))
					b.setEnv(t, "COMPOSE_PROJECT_NAME", "museion")
					b.addToEnv(t, line)
					b.composeReads(t, "before", testImage+":1.2.3")
				},
			}.run(t)
		})
	}
}

// compose.override.yaml wins over the version in .env.
func TestUpdateComparesImageOfOverride(t *testing.T) {
	for image, want := range map[string]string{
		"mirror:5000/museion:1.3.0":                             "already has version 1.3.0",
		"mirror:5000/museion:1.4.0":                             "1.4.0",
		"mirror:5000/museion":                                   testManualSteps,
		"museion:1.2.3@sha256:" + strings.Repeat("0", 64):       testManualSteps,
		"mirror:5000/museion@sha256:" + strings.Repeat("0", 64): testManualSteps,
	} {
		t.Run(image, func(t *testing.T) {
			b := newUpdateBench(t, "1.2.3", "1.3.0")
			b.composeReads(t, "museion", image)
			before := b.files(t)
			if err := b.update(t); !strings.Contains(b.said(err), want) || len(b.questions.confirmed) > 0 {
				t.Errorf("update = %v and said %q, want %q and no question", err, b.out, want)
			}
			b.wantsUntouched(t, before)
		})
	}
}

// Without an answer of compose nobody knows the project or the version. Its message can
// have a line of .env, with a secret.
func TestUpdateRefusesWhatComposeCannotRead(t *testing.T) {
	for name, prepare := range map[string]func(b *updateBench){
		"compose fails": func(b *updateBench) {
			b.docker.outputs["compose config"] = ""
			b.docker.errors["compose config"] = errors.New(`unterminated quoted value "SETUPTOKEN234567`)
		},
		"no JSON":    func(b *updateBench) { b.docker.outputs["compose config"] = "SETUP_TOKEN: SETUPTOKEN234567" },
		"no project": func(b *updateBench) { b.docker.outputs["compose config"] = "{}" },
	} {
		t.Run(name, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{"docker compose cannot read the files", testManualSteps},
				prepare: func(_ *testing.T, b *updateBench) { prepare(b) },
			}.run(t)
		})
	}
}

// oldComposeReads is composeReads for compose 2.17.0, the oldest that the installer takes.
// Its JSON has no name; its YAML starts with nameLine.
func (b *updateBench) oldComposeReads(nameLine string) {
	delete(b.docker.outputs, "compose config")
	b.compose.old = true
	services := `"services":{"db":{"image":"` + oldImages.postgres + `"},"server":{"image":"` + testImage +
		`:1.2.3","environment":{"DB_DRIVER":"postgres","DB_HOST":"db"}}}`
	b.docker.outputs["compose config --format json"] = `{"networks":{"default":{"name":"other_default"}},` + services + `}`
	b.docker.outputs["compose config --format yaml"] = nameLine +
		"services:\n  server:\n    environment:\n      SETUP_TOKEN: SETUPTOKEN234567\n    image: " + testImage + ":1.2.3\n" +
		"networks:\n  default:\n    name: other_default\n"
}

func TestUpdateWithOldCompose(t *testing.T) {
	b := newUpdateBench(t, "1.2.3", "1.3.0")
	b.oldComposeReads("name: museion\n")
	before := b.files(t)
	if err := b.update(t); !errors.Is(err, ErrCancelled) {
		t.Errorf("update = %v, want that it asks and the user cancels", err)
	}
	if want := [][3]string{{b.dir, "1.2.3", "1.3.0"}}; !slices.Equal(b.questions.confirmed, want) {
		t.Errorf("asked to confirm %q, want %q", b.questions.confirmed, want)
	}
	b.wantsUntouched(t, before)
}

// YAML has quotes around a name that would be a number or a date without them.
func TestUpdateRefusesProjectOfAnotherFolderWithOldCompose(t *testing.T) {
	for name, line := range map[string]string{"before": "name: before\n", "123": "name: \"123\"\n"} {
		t.Run(name, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{`"` + name + `"`, "from another one", testManualSteps},
				prepare: func(t *testing.T, b *updateBench) {
					file := projectCases()[0].file(t, b.bench)
					b.docker.outputs["compose ls"] = composeLS(t, name, file)
					b.oldComposeReads(line)
				},
			}.run(t)
		})
	}
}

func TestUpdateRefusesOldComposeWithoutProject(t *testing.T) {
	for name, prepare := range map[string]func(b *updateBench){
		"no name": func(b *updateBench) { b.oldComposeReads("") },
		"compose fails": func(b *updateBench) {
			b.oldComposeReads("name: museion\n")
			b.docker.errors["compose config --format yaml"] = errors.New(`unterminated quoted value "SETUPTOKEN234567`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{"docker compose cannot read the files", testManualSteps},
				prepare: func(_ *testing.T, b *updateBench) { prepare(b) },
			}.run(t)
		})
	}
}

// runsProject makes docker know the project of the installation by file. Its name is that
// of .env, not that of the folder.
func (b *updateBench) runsProject(t *testing.T, file string) {
	t.Helper()
	b.setEnv(t, "COMPOSE_PROJECT_NAME", "before")
	b.compose.project = "before"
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
				b.wantsUntouched(t, before, testLockName, testStagingName+"*")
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

func TestFormConfirmBackup(t *testing.T) {
	for name, tc := range map[string]struct {
		typed string
		want  error
	}{
		"yes":            {"y\n", nil},
		"no":             {"n\n", ErrCancelled},
		"only Enter":     {"\n", ErrCancelled},
		"the input ends": {"", errNoTerminal},
	} {
		t.Run(name, func(t *testing.T) {
			f, out := realForm(strings.NewReader(tc.typed))
			var ask updateQuestions = f
			if err := ask.confirmBackup(t.Context()); !errors.Is(err, tc.want) {
				t.Errorf("confirmBackup = %v, want %v", err, tc.want)
			}
			if !strings.Contains(out.String(), "backup") {
				t.Errorf("the question does not name the backup:\n%s", out)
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
