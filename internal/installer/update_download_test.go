package installer

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	testOldImage = testImage + ":1.2.3"
	testNewImage = testImage + ":1.3.0"
	testMirror   = "mirror:5000/museion"
)

func useSQLite(a *answers) { a.DB = database{Driver: driverSQLite} }

func useMySQL(a *answers) { a.DB = database{Driver: driverMySQL} }

func useRustFS(a *answers) {
	useSQLite(a)
	_ = generatedRustFS(a) // it never fails
}

// wantsStaged fails unless compose was asked about the new files in names, with the
// override and the .env of the installation, in which only the version is new.
func (b *updateBench) wantsStaged(t *testing.T, names ...string) {
	t.Helper()
	if len(b.compose.checks) == 0 {
		t.Errorf("compose was not asked about the new files: docker %q", b.docker.calls)
		return
	}
	check := b.compose.checks[len(b.compose.checks)-1]
	if check.projectDir != b.dir {
		t.Errorf("the project directory is %s, want %s: the override may have relative paths", check.projectDir, b.dir)
	}
	if len(check.open) > 0 {
		t.Errorf("others can read %q", check.open)
	}
	if !slices.Equal(check.names, names) {
		t.Fatalf("checked the files %q, want %q", check.names, names)
	}
	for i, name := range names {
		if want := b.expectedFile(t, name); check.contents[i] != want {
			t.Errorf("checked %s with\n%s\nwant\n%s", name, check.contents[i], want)
		}
	}
	if got := lastValue(check.env, "MUSEION_VERSION"); got != b.in.opts.Version {
		t.Errorf("checked the version %q, want %q", got, b.in.opts.Version)
	}
	ours, err := os.ReadFile(filepath.Join(b.dir, envFile))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := withoutVersion(check.env), withoutVersion(string(ours)); !slices.Equal(got, want) {
		t.Errorf("checked .env with the other lines\n%q\nwant\n%q", got, want)
	}
}

// expectedFile is the new compose file, or the override of the installation.
func (b *updateBench) expectedFile(t *testing.T, name string) string {
	t.Helper()
	files := b.in.opts.Compose
	if name == overrideFile {
		files = os.DirFS(b.dir)
	}
	data, err := fs.ReadFile(files, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// withoutVersion has the lines of a .env that an update must keep.
func withoutVersion(env string) []string {
	return slices.DeleteFunc(strings.Split(env, "\n"), func(line string) bool {
		return strings.HasPrefix(line, "MUSEION_VERSION=")
	})
}

func TestUpdateChecksTheNewFiles(t *testing.T) {
	for name, tc := range map[string]struct {
		answers  func(*answers)
		override bool
		want     []string
	}{
		"SQLite":                {useSQLite, false, []string{composeFile}},
		"MySQL and an override": {useMySQL, true, []string{composeFile, mysqlFile, overrideFile}},
		"RustFS and an override": {func(a *answers) {
			useRustFS(a)
			a.DB.Driver = driverPostgres
		}, true, []string{composeFile, postgresFile, rustfsFile, overrideFile}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newUpdateBench(t, "1.2.3", "1.3.0")
			b.installs(t, "1.2.3", tc.answers)
			if tc.override {
				b.overrides(t, map[string]fakeService{"server": {Environment: map[string]string{"LOG_LEVEL": "debug"}}})
			}
			b.addToEnv(t, "# mine\nOWN_LINE='kept as it is' # a comment")
			before := b.files(t)
			b.questions.confirm = func() error {
				b.wantsStaged(t, tc.want...)
				return ErrCancelled
			}
			if err := b.update(t); !errors.Is(err, ErrCancelled) || len(b.questions.confirmed) != 1 {
				t.Errorf("update = %v after the confirmations %q, want one", err, b.questions.confirmed)
			}
			b.wantsUntouched(t, before)
		})
	}
}

// A folder that was there before the update is not of this update, whatever its name: the
// server can have its database in it.
func TestUpdateKeepsFoldersOfOthers(t *testing.T) {
	outcomes := map[string]struct {
		prepare func(b *updateBench)
		want    func(err error) bool
	}{
		"answered no": {
			func(b *updateBench) { b.questions.confirm = func() error { return ErrCancelled } },
			func(err error) bool { return errors.Is(err, ErrCancelled) },
		},
		"downloaded": {func(*updateBench) {}, func(err error) bool { return err != nil }}, // until T04
		"refused": {
			func(b *updateBench) { b.in.opts.Compose = releaseFiles("new", releaseImages{postgres: "postgres:19"}) },
			func(err error) bool { return err != nil && strings.Contains(err.Error(), "postgres:19") },
		},
		"a file is missing": {
			func(b *updateBench) { b.in.opts.Compose = fstest.MapFS{} },
			func(err error) bool { return err != nil && !errors.Is(err, ErrCancelled) },
		},
	}
	for name, tc := range outcomes {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{}.bench(t)
			for path, content := range map[string]string{
				"museion.db": "SQLite format 3", "books/one.epub": "a book",
				composeFile: "of another update", envFile: "of another update",
			} {
				path = filepath.Join(b.dir, testStagingName, path)
				if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o644)); err != nil {
					t.Fatal(err)
				}
			}
			tc.prepare(b)
			before := b.files(t)
			if err := b.update(t); !tc.want(err) {
				t.Errorf("update = %v", err)
			}
			b.wantsOnlyDownloads(t, before)
		})
	}
}

// listLines are ways to list the files in names, of the installation in dir, that compose
// 2.17.0 and 5.8.1 read the same.
func listLines(dir string, names ...string) map[string]string {
	list := strings.Join(names, ":")
	return map[string]string{
		"double quotes":   `COMPOSE_FILE="` + list + `"`,
		"single quotes":   `COMPOSE_FILE='` + list + `' # mine`,
		"comment":         "COMPOSE_FILE=" + list + " # mine",
		"export":          "export COMPOSE_FILE=" + list,
		"colon":           "COMPOSE_FILE: " + list,
		"spaces":          "COMPOSE_FILE = " + list,
		"separator":       "COMPOSE_PATH_SEPARATOR=,\nCOMPOSE_FILE=" + strings.Join(names, ","),
		"dot":             "COMPOSE_FILE=./" + strings.Join(names, ":./"),
		"through parent":  "COMPOSE_FILE=../" + filepath.Base(dir) + "/" + strings.Join(names, ":../"+filepath.Base(dir)+"/"),
		"absolute":        "COMPOSE_FILE=" + dir + "/" + strings.Join(names, ":"+dir+"/"),
		"quotes with dot": `export COMPOSE_FILE="./` + strings.Join(names, ":./") + `" # mine`,
	}
}

// listsFiles puts a line of listLines in .env in place of that of the installer.
func (b *updateBench) listsFiles(t *testing.T, line string) {
	t.Helper()
	env, err := os.ReadFile(filepath.Join(b.dir, envFile))
	if err != nil {
		t.Fatal(err)
	}
	lines := slices.DeleteFunc(strings.Split(strings.TrimSpace(string(env)), "\n"), func(line string) bool {
		return strings.HasPrefix(line, "COMPOSE_FILE=")
	})
	if err := writeFile(b.dir, envFile, []byte(strings.Join(append(lines, line), "\n")+"\n")); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateChecksTheFilesThatComposeReads(t *testing.T) {
	for name := range listLines("") {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{override: map[string]fakeService{"proxy": {Image: "caddy:2"}}}.bench(t)
			b.listsFiles(t, listLines(b.dir, composeFile, postgresFile, overrideFile)[name])
			before := b.files(t)
			b.questions.confirm = func() error {
				b.wantsStaged(t, composeFile, postgresFile, overrideFile)
				return ErrCancelled
			}
			if err := b.update(t); !errors.Is(err, ErrCancelled) {
				t.Errorf("update = %v, want ErrCancelled", err)
			}
			b.wantsUntouched(t, before)
		})
	}
}

// Without COMPOSE_FILE, compose finds the override itself, and one that ends in .yml first.
func TestUpdateChecksTheFilesThatComposeFinds(t *testing.T) {
	for name, overrides := range map[string][]string{
		"no override": nil, "yaml": {overrideFile}, "yml": {"compose.override.yml"},
		"both": {"compose.override.yml", overrideFile},
	} {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{answers: useSQLite}.bench(t)
			b.setEnv(t, "COMPOSE_FILE", "")
			images := []string{testNewImage}
			for i, file := range overrides {
				image := file + ":1"
				if i == 0 {
					images = []string{image, testNewImage}
				}
				project := fakeProject{Services: map[string]fakeService{"proxy": {Image: image}}}
				if err := writeFile(b.dir, file, []byte(project.text())); err != nil {
					t.Fatal(err)
				}
			}
			before := b.files(t)
			err := b.update(t)
			slices.Sort(b.compose.pulled)
			if !slices.Equal(b.compose.pulled, images) {
				t.Errorf("downloaded %q, want %q; update = %v", b.compose.pulled, images, err)
			}
			b.wantsOnlyDownloads(t, before)
		})
	}
}

// The message of compose can quote a secret, which updateWith looks for in the output.
func TestUpdateRefusesNewFilesThatDoNotWork(t *testing.T) {
	answers := func(answer string, err error) func(*testing.T, *updateBench) {
		return func(_ *testing.T, b *updateBench) {
			b.compose.onCheck = func() (string, error) { return answer, err }
		}
	}
	for _, tt := range []refusalCase{
		{
			name: "compose refuses", want: []string{testManualSteps},
			prepare: answers("", errors.New(`services.server.environment: invalid "SETUPTOKEN234567"`)),
		},
		{name: "no JSON", want: []string{testManualSteps}, prepare: answers("SETUP_TOKEN: SETUPTOKEN234567", nil)},
		{name: "no services", prepare: answers("{}", nil)},
		{name: "a file is missing", prepare: func(_ *testing.T, b *updateBench) { b.in.opts.Compose = fstest.MapFS{} }},
	} {
		tt.from, tt.to = "1.2.3", "1.3.0"
		t.Run(tt.name, tt.run)
	}
}

// With a fixed image in the override, the new MUSEION_VERSION would not change what runs.
func TestUpdateRefusesFixedImages(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("0", 64)
	for name, tc := range map[string]struct{ server, migrate, want string }{
		"server":                          {server: testOldImage, want: testOldImage},
		"server of another registry":      {server: testMirror + ":1.2.3", want: testMirror + ":1.2.3"},
		"migrate":                         {migrate: testOldImage, want: testOldImage},
		"both":                            {server: testOldImage, migrate: testOldImage, want: testOldImage},
		"migrate without a tag":           {migrate: testMirror, want: testMirror},
		"migrate with latest":             {migrate: testImage + ":latest", want: testImage + ":latest"},
		"migrate with a digest":           {migrate: testMirror + digest, want: testMirror + digest},
		"migrate with version and digest": {migrate: testNewImage + digest, want: testNewImage + digest},
	} {
		t.Run(name, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{overrideFile, tc.want},
				prepare: func(t *testing.T, b *updateBench) {
					b.overrides(t, map[string]fakeService{"server": {Image: tc.server}, "migrate": {Image: tc.migrate}})
				},
			}.run(t)
		})
	}
}

func TestUpdateRefusesAnotherMajorDatabase(t *testing.T) {
	for name, tc := range map[string]struct {
		answers func(*answers)
		images  releaseImages
	}{
		"PostgreSQL":                {func(*answers) {}, releaseImages{postgres: "postgres:19-alpine"}},
		"an older PostgreSQL":       {func(*answers) {}, releaseImages{postgres: "postgres:17-alpine"}},
		"PostgreSQL without number": {func(*answers) {}, releaseImages{postgres: "postgres:alpine"}},
		"MySQL":                     {useMySQL, releaseImages{mysql: "mysql:9.7"}},
	} {
		t.Run(name, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{testManualSteps},
				prepare: func(t *testing.T, b *updateBench) {
					b.installs(t, "1.2.3", tc.answers)
					b.in.opts.Compose = releaseFiles("new", tc.images)
				},
			}.run(t)
		})
	}
}

// The file of the database is that of the installer also if .env names it in another way.
func TestUpdateRefusesAnotherMajorDatabaseWrittenByHand(t *testing.T) {
	for name := range listLines("") {
		t.Run(name, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{oldImages.postgres, "postgres:19-alpine", testManualSteps},
				prepare: func(t *testing.T, b *updateBench) {
					b.listsFiles(t, listLines(b.dir, composeFile, postgresFile)[name])
					b.in.opts.Compose = releaseFiles("new", releaseImages{postgres: "postgres:19-alpine"})
				},
			}.run(t)
		})
	}
}

func TestUpdateDownloadsRustFSWrittenByHand(t *testing.T) {
	for name := range listLines("") {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{answers: useRustFS}.bench(t)
			b.listsFiles(t, listLines(b.dir, composeFile, rustfsFile)[name])
			before := b.files(t)
			err := b.update(t)
			slices.Sort(b.compose.pulled)
			if want := []string{testNewImage, newImages.rustfs}; !slices.Equal(b.compose.pulled, want) {
				t.Errorf("downloaded %q, want %q; update = %v", b.compose.pulled, want, err)
			}
			b.wantsOnlyDownloads(t, before)
		})
	}
}

func TestMajorChanged(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		want     bool
	}{
		{"postgres:18-alpine", "postgres:18-alpine", false},
		{"postgres:18-alpine", "postgres:18.2-alpine", false},
		{"postgres:18.1", "mirror:5000/library/postgres:18.2", false},
		{"mysql:8.4", "mysql:8.4.7", false},
		{"postgres:17-alpine", "postgres:18-alpine", true},
		{"postgres:18-alpine", "postgres:17-alpine", true},
		{"postgres:1", "postgres:18", true},
		{"mysql:8.4", "mysql:9.4", true},
		// The same image is no change, whatever its tag says.
		{"postgres:latest", "postgres:latest", false},
		{"postgres", "postgres", false},
		{"postgres@sha256:18aa", "postgres@sha256:18aa", false},
		// A tag that cannot be read. A port and a digest are not tags.
		{"postgres:latest", "postgres:18", true},
		{"postgres:18", "postgres:alpine", true},
		{"postgres", "postgres:18", true},
		{"mirror:18/postgres", "mirror:18/postgres:18", true},
		{"postgres@sha256:18aa", "postgres@sha256:18bb", true},
		{"", "postgres:18", true},
	} {
		if got := majorChanged(tc.from, tc.to); got != tc.want {
			t.Errorf("majorChanged(%q, %q) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

type downloadCase struct {
	answers  func(*answers)
	override map[string]fakeService
	prepare  func(b *updateBench)
	want     []string // the images, sorted
}

func downloadCases() map[string]downloadCase {
	fixedToNew := testMirror + ":1.3.0"
	mirrored := fakeService{Image: testMirror + ":${MUSEION_VERSION}"}
	external := fakeService{Environment: map[string]string{"DB_DRIVER": "postgres", "DB_HOST": "pg.example.com"}}
	return map[string]downloadCase{
		"SQLite":     {answers: useSQLite, want: []string{testNewImage}},
		"PostgreSQL": {want: []string{testNewImage, newImages.postgres}},
		"MySQL":      {answers: useMySQL, want: []string{testNewImage, newImages.mysql}},
		"RustFS":     {answers: useRustFS, want: []string{testNewImage, newImages.rustfs}},
		"an existing database server": {
			answers: useSQLite, override: map[string]fakeService{"server": external, "migrate": external},
			want: []string{testNewImage},
		},
		// An exact tag never moves.
		"the server is here already": {
			prepare: func(b *updateBench) { b.compose.local = []string{testNewImage} },
			want:    []string{newImages.postgres},
		},
		"the version from another registry": {
			answers: useSQLite, override: map[string]fakeService{"server": mirrored, "migrate": mirrored},
			want: []string{fixedToNew},
		},
		"migrate fixed to the new version": {
			answers: useSQLite, override: map[string]fakeService{"migrate": {Image: fixedToNew}},
			want: []string{testNewImage, fixedToNew},
		},
		"a database fixed in the override": {
			override: map[string]fakeService{"db": {Image: "postgres:17-alpine"}},
			want:     []string{testNewImage, "postgres:17-alpine"},
		},
		"a service of the owner": {
			answers: useSQLite, override: map[string]fakeService{"proxy": {Image: "caddy:2"}},
			want: []string{"caddy:2", testNewImage},
		},
		"compose 2.17": {
			prepare: func(b *updateBench) { b.compose.old = true },
			want:    []string{testNewImage, newImages.postgres},
		},
	}
}

// bench has an installation that the user confirms to update.
func (tc downloadCase) bench(t *testing.T) *updateBench {
	t.Helper()
	b := newUpdateBench(t, "1.2.3", "1.3.0")
	if tc.answers != nil {
		b.installs(t, "1.2.3", tc.answers)
	}
	if tc.override != nil {
		b.overrides(t, tc.override)
	}
	if tc.prepare != nil {
		tc.prepare(b)
	}
	b.questions.confirm = func() error { return nil }
	return b
}

func TestUpdateDownloadsTheNewImages(t *testing.T) {
	for name, tc := range downloadCases() {
		t.Run(name, func(t *testing.T) {
			b := tc.bench(t)
			before := b.files(t)
			// While they are downloaded, the old server runs on its files.
			b.compose.onPull = func(image string) error {
				if len(b.questions.confirmed) != 1 {
					t.Errorf("downloads %s after the confirmations %q, want one", image, b.questions.confirmed)
				}
				b.wantsOnlyDownloads(t, before, testLockName, testStagingName+"*")
				return nil
			}
			err := b.update(t)
			slices.Sort(b.compose.pulled)
			if !slices.Equal(b.compose.pulled, tc.want) {
				t.Errorf("downloaded %q, want %q; update = %v after docker %q", b.compose.pulled, tc.want, err, b.docker.calls)
			}
		})
	}
}

func TestUpdateDownloadFails(t *testing.T) {
	for name, image := range map[string]string{
		"the server": testNewImage, "the database": newImages.postgres,
	} {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{}.bench(t)
			b.compose.onPull = func(pulled string) error {
				if pulled == image {
					return errors.New("no space left on device")
				}
				return nil
			}
			before := b.files(t)
			err := b.update(t)
			if err == nil || errors.Is(err, ErrCancelled) || !strings.Contains(err.Error(), "no space left on device") {
				t.Errorf("update = %v, want that the download failed", err)
			}
			if !slices.Contains(b.compose.pulled, image) {
				t.Errorf("downloaded %q, want that it tried %s", b.compose.pulled, image)
			}
			b.wantsOnlyDownloads(t, before)
		})
	}
}

func TestUpdateInterrupted(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare   func(b *updateBench, interrupt func() error)
		confirmed int
	}{
		"while compose checks the new files": {func(b *updateBench, interrupt func() error) {
			b.compose.onCheck = func() (string, error) { return "", interrupt() }
		}, 0},
		"during the download": {func(b *updateBench, interrupt func() error) {
			b.compose.onPull = func(string) error { return interrupt() }
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{}.bench(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			tc.prepare(b, func() error { cancel(); return context.Canceled })
			before := b.files(t)
			if err := b.updateWith(ctx, t); !errors.Is(err, ErrCancelled) {
				t.Errorf("update = %v, want ErrCancelled", err)
			}
			if got := len(b.questions.confirmed); got != tc.confirmed {
				t.Errorf("asked to confirm %d times, want %d", got, tc.confirmed)
			}
			b.wantsOnlyDownloads(t, before)
		})
	}
}
