package installer

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const testRecordName = ".museion-update.json"

// testRecord is what an update leaves until it is finished.
type testRecord struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Backup string `json:"backup"`
}

// record is the record in the folder, and whether there is one.
func (b *updateBench) record(t *testing.T) (record testRecord, found bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(b.dir, testRecordName))
	if errors.Is(err, os.ErrNotExist) {
		return testRecord{}, false
	}
	if err == nil {
		err = json.Unmarshal(data, &record)
	}
	if err != nil {
		t.Fatal(err)
	}
	return record, true
}

// newBackups are the names of the finished backups that are not in before.
func (b *updateBench) newBackups(t *testing.T, before map[string]map[string]string) (names []string) {
	t.Helper()
	for name := range b.backups(t) {
		if _, ok := before[name]; !ok {
			names = append(names, name)
		}
	}
	return names
}

// wantsSameBackups fails if a backup of before was changed.
func (b *updateBench) wantsSameBackups(t *testing.T, before map[string]map[string]string) {
	t.Helper()
	after := b.backups(t)
	for name, files := range before {
		if !maps.Equal(after[name], files) {
			t.Errorf("the backup %s has now %q, want %q", name, after[name], files)
		}
	}
}

// wantsUpdated fails unless the update worked: the new version runs with the new compose
// files, and all else is as before. before has the files of then.
func (b *updateBench) wantsUpdated(t *testing.T, err error, before map[string]string) {
	t.Helper()
	if err != nil {
		t.Errorf("update = %v after docker %q", err, b.docker.calls)
		return
	}
	b.wantsNewFiles(t, before)
	b.wantsAllRun(t)
	if len(b.compose.hot) > 0 {
		t.Errorf("backed up %q while the server ran", b.compose.hot)
	}
}

// wantsNewFiles fails unless only the compose files of the installer and the version in .env
// are new. Of its own, an update leaves only the backups.
func (b *updateBench) wantsNewFiles(t *testing.T, before map[string]string) {
	t.Helper()
	want, after := maps.Clone(before), b.files(t, testBackupsName)
	maps.DeleteFunc(want, func(path, _ string) bool {
		return path == filepath.Join(b.dir, testRecordName) || strings.HasPrefix(path, filepath.Join(b.dir, testBackupsName))
	})
	for _, name := range []string{composeFile, postgresFile, mysqlFile, rustfsFile} {
		if path := filepath.Join(b.dir, name); want[path] != "" {
			want[path] = "-rw------- " + b.expectedFile(t, name)
		}
	}
	env := filepath.Join(b.dir, envFile)
	if got := lastValue(after[env], "MUSEION_VERSION"); got != b.in.opts.Version {
		t.Errorf("the version in .env is %q, want %q", got, b.in.opts.Version)
	}
	if got, lines := withoutVersion(after[env]), withoutVersion(want[env]); !slices.Equal(got, lines) {
		t.Errorf(".env has now the other lines\n%q\nwant\n%q", got, lines)
	}
	delete(want, env)
	delete(after, env)
	if !maps.Equal(after, want) {
		t.Errorf("the files are\n%q\nwant\n%q", after, want)
	}
}

// wantsAllRun fails unless all services run and are healthy, with the images that the files
// name now.
func (b *updateBench) wantsAllRun(t *testing.T) {
	t.Helper()
	for name, service := range b.project(t).Services {
		container := b.compose.ours[name]
		if container == nil || container.image != service.Image {
			t.Errorf("%s has the image %q, want %q", name, b.compose.image(name), service.Image)
			continue
		}
		if !endsByItself(name) && (container.state != stateRunning || container.health != "healthy") {
			t.Errorf("%s is %s and %s, want that it runs and is healthy", name, container.state, container.health)
		}
	}
}

// checkStart makes the update fail the test if something of the new version starts before
// there is a backup, a record of it, and all new files. What the user read until then is
// forgotten.
func (b *updateBench) checkStart(t *testing.T) {
	t.Helper()
	b.compose.onStart = func(service string) error {
		if !slices.Contains(museionServices, service) {
			return nil
		}
		b.out.Reset()
		record, _ := b.record(t)
		names := slices.Collect(maps.Keys(b.backups(t)))
		if len(names) != 1 || record != (testRecord{"1.2.3", "1.3.0", testBackupsName + "/" + names[0]}) {
			t.Errorf("%s starts with the record %q and the backups %q", service, record, names)
		}
		if got := b.env(t, "MUSEION_VERSION"); got != "1.3.0" || b.compose.image(service) != b.project(t).Services[service].Image {
			t.Errorf("%s starts with %s, and .env has the version %s", service, b.compose.image(service), got)
		}
		for _, name := range []string{composeFile, postgresFile, mysqlFile, rustfsFile} {
			got, err := os.ReadFile(filepath.Join(b.dir, name))
			if err == nil && string(got) != b.expectedFile(t, name) {
				t.Errorf("%s starts with the old %s", service, name)
			}
		}
		return nil
	}
}

func TestUpdateSwitchesTheVersion(t *testing.T) {
	mirrored := fakeService{Image: testMirror + ":${MUSEION_VERSION}"}
	for name, tc := range map[string]struct {
		answers  func(*answers)
		override map[string]fakeService
		prepare  func(b *updateBench)
		said     []string
	}{
		"SQLite":     {answers: useSQLite},
		"PostgreSQL": {},
		"MySQL":      {answers: useMySQL},
		// The user must know that the backup does not have the books.
		"RustFS": {answers: useRustFS, said: []string{"RustFS"}},
		"an override and lines of the owner": {
			override: map[string]fakeService{"proxy": {Image: "caddy:2"}}, said: []string{overrideFile},
		},
		"a database server of the owner": {answers: useSQLite, override: ownServer()},
		"another registry":               {override: map[string]fakeService{"server": mirrored, "migrate": mirrored}},
		"compose 2.17":                   {prepare: func(b *updateBench) { b.compose.old = true }},
	} {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{answers: tc.answers, override: tc.override, prepare: tc.prepare}.bench(t)
			b.addToEnv(t, "# mine\nOWN_LINE='kept as it is' # a comment\nLOG_LEVEL = debug")
			before := b.files(t)
			b.checkStart(t)
			err := b.update(t)
			b.wantsUpdated(t, err, before)
			backups := b.newBackups(t, nil)
			if len(b.compose.began) == 0 || len(backups) != 1 {
				t.Errorf("started %q with the backups %q, want one", b.compose.began, backups)
			}
			for _, want := range slices.Concat(backups, tc.said, []string{"1.3.0"}) {
				if !strings.Contains(b.out.String(), want) {
					t.Errorf("said %q once the server started, want %q in it", b.out, want)
				}
			}
		})
	}
}

// Nobody who changed compose.yaml by hand may look for their lines in vain.
func TestUpdateSaysWhereChangesOfTheOwnerGo(t *testing.T) {
	b := downloadCase{answers: useSQLite}.bench(t)
	own := `{"x-release":"mine","services":` + strings.SplitN(b.contents(t, []string{composeFile})[0], `"services":`, 2)[1]
	if err := writeFile(b.dir, composeFile, []byte(own)); err != nil {
		t.Fatal(err)
	}
	before := b.files(t)
	err := b.update(t)
	b.wantsUpdated(t, err, before)
	b.wantsSaid(t, err, overrideFile)
	for name, files := range b.backups(t) {
		if files[composeFile] != own {
			t.Errorf("the backup %s has the compose.yaml %q, want that of the owner", name, files[composeFile])
		}
	}
}

var (
	saysThatItIsDown = regexp.MustCompile(`(?i)stopped|not (get |become )?healthy|did not start`)
	saysToRunAgain   = regexp.MustCompile(`(?i)again`)
)

// wantsHalfSwitched fails unless the installation has the new version and does not run the
// old one, and the user knows that and how to go on. It returns the name of the backup.
func (b *updateBench) wantsHalfSwitched(t *testing.T, err error) string {
	t.Helper()
	record, found := b.record(t)
	folder := filepath.Base(record.Backup)
	if want := (testRecord{b.from(t, folder), b.in.opts.Version, testBackupsName + "/" + folder}); !found || record != want {
		t.Fatalf("the record is %q, want %q; update = %v", record, want, err)
	}
	if got := b.env(t, "MUSEION_VERSION"); got != b.in.opts.Version {
		t.Errorf("the version in .env is %q, want %q", got, b.in.opts.Version)
	}
	if b.compose.runs("server") && b.compose.image("server") == testOldImage {
		t.Error("the old server runs: what users write now is not in the backup")
	}
	if len(b.backups(t)[folder]) == 0 {
		t.Errorf("the backup of the record %q is not there: %q", record, b.backups(t))
	}
	if staged := b.stagingFolders(t); len(staged) > 0 {
		t.Errorf("left %q", staged)
	}
	said := b.said(err)
	if err == nil || !strings.Contains(said, folder) || !saysThatItIsDown.MatchString(said) || !saysToRunAgain.MatchString(said) {
		t.Errorf("update = %v and said %q, want that the server is down, the backup %s, and to run it again", err, said, folder)
	}
	return folder
}

// from is the version that a backup folder says it is from.
func (b *updateBench) from(t *testing.T, folder string) string {
	t.Helper()
	from, _, ok := strings.Cut(folder, "-to-"+b.in.opts.Version+"-")
	if !ok {
		t.Errorf("the backup folder is %q, want one to %s", folder, b.in.opts.Version)
	}
	return from
}

// wantsFinished runs the update again, now that nothing is in its way. It must keep the
// backups that are there and make none.
func (b *updateBench) wantsFinished(t *testing.T, before map[string]string) {
	t.Helper()
	backups, copied := b.backups(t), len(b.compose.backedUp)
	b.compose.onStart, b.compose.sick = nil, nil
	b.wantsUpdated(t, b.update(t), before)
	b.wantsSameBackups(t, backups)
	if made := b.newBackups(t, backups); len(made) > 0 || len(b.compose.backedUp) > copied {
		t.Errorf("made the new backups %q, and copied %q", made, b.compose.backedUp[copied:])
	}
}

func TestUpdateStartFails(t *testing.T) {
	refuse := func(service, message string) func(b *updateBench) {
		return func(b *updateBench) {
			b.compose.onStart = func(started string) error {
				if started == service {
					return errors.New(message)
				}
				return nil
			}
		}
	}
	for name, tc := range map[string]struct {
		answers func(*answers)
		prepare func(b *updateBench)
	}{
		"the migration fails":        {func(*answers) {}, refuse("migrate", "exit 1")},
		"the server does not start":  {useMySQL, refuse("server", "port is already allocated")},
		"the server is not healthy":  {useSQLite, func(b *updateBench) { b.compose.sick = []string{"server"} }},
		"the database does not come": {func(*answers) {}, refuse("db", "no space left on device")},
	} {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{answers: tc.answers, prepare: tc.prepare}.bench(t)
			before := b.files(t)
			err := b.update(t)
			if errors.Is(err, ErrCancelled) {
				t.Errorf("update = %v, want that the server did not start", err)
			}
			folder := b.wantsHalfSwitched(t, err)
			for _, want := range []string{"db | could not start", readme + "/deployment.md", folder} {
				b.wantsSaid(t, err, want)
			}
			b.wantsFinished(t, before)
		})
	}
}
