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

// addFiles writes files, by their path in the installation folder.
func (b *updateBench) addFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for path, content := range files {
		addFile(t, filepath.Join(b.dir, path), content)
	}
}

func addFile(t *testing.T, path, content string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(content), 0o600)); err != nil {
		t.Fatal(err)
	}
}

// A folder with the name of the staging folder is of the owner if museion did not mark it:
// the server can have its database in it.
func TestUpdateStopsAtFolderOfOwner(t *testing.T) {
	staging := func(b *updateBench) string { return filepath.Join(b.dir, testStagingName) }
	for name, prepare := range map[string]func(*testing.T, *updateBench){
		"data": func(t *testing.T, b *updateBench) {
			b.addFiles(t, map[string]string{
				testStagingName + "/museion.db": "SQLite format 3", testStagingName + "/books/one.epub": "a book",
			})
		},
		"names of the installer": func(t *testing.T, b *updateBench) {
			b.addFiles(t, map[string]string{
				testStagingName + "/" + composeFile: "mine", testStagingName + "/" + envFile: "mine",
			})
		},
		"empty": func(t *testing.T, b *updateBench) {
			if err := os.Mkdir(staging(b), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"a file": func(t *testing.T, b *updateBench) { b.addFiles(t, map[string]string{testStagingName: "mine"}) },
		"a link": func(t *testing.T, b *updateBench) {
			b.addFiles(t, map[string]string{"data/museion.db": "SQLite format 3"})
			if err := os.Symlink("data", staging(b)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			refusalCase{from: "1.2.3", to: "1.3.0", want: []string{testStagingName, "nothing was changed"}, prepare: prepare}.run(t)
		})
	}
}

// killedUpdate leaves what an update has in the folder when it is killed during the
// question, with the secrets in it.
func (b *updateBench) killedUpdate(t *testing.T) {
	t.Helper()
	kept := t.TempDir()
	b.questions.confirm = func() error {
		if err := os.CopyFS(kept, os.DirFS(b.dir)); err != nil {
			t.Fatal(err)
		}
		return ErrCancelled
	}
	if err := b.update(t); !errors.Is(err, ErrCancelled) {
		t.Fatalf("update = %v, want ErrCancelled", err)
	}
	left := filepath.Join(kept, testStagingName)
	if err := os.CopyFS(filepath.Join(b.dir, testStagingName), os.DirFS(left)); err != nil {
		t.Fatalf("no staging folder %s while it asks: %v", testStagingName, err)
	}
	if !b.hasStagedSecret(t) {
		t.Fatal("the killed update left no secret, so this tests nothing")
	}
	b.questions.confirmed = nil
	b.questions.confirm = func() error { return nil }
}

// hasStagedSecret reports whether a file under a staging folder has the setup token.
func (b *updateBench) hasStagedSecret(t *testing.T) bool {
	t.Helper()
	for path, content := range b.files(t) {
		rel, err := filepath.Rel(b.dir, path)
		if err == nil && strings.HasPrefix(rel, testStagingName) && strings.Contains(content, "SETUP_TOKEN=") {
			return true
		}
	}
	return false
}

// stagingFolders are the names in the installation folder that begin as the staging folder.
func (b *updateBench) stagingFolders(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(b.dir, testStagingName+"*"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, path := range found {
		if name := filepath.Base(path); name != testLockName && name != testRecordName {
			names = append(names, name)
		}
	}
	return names
}

func TestUpdateRemovesWhatAKilledOneLeft(t *testing.T) {
	b := downloadCase{}.bench(t)
	before := b.files(t)
	b.killedUpdate(t)
	b.questions.confirm = func() error {
		b.wantsStaged(t, composeFile, postgresFile)
		if found := b.stagingFolders(t); !slices.Equal(found, []string{testStagingName}) {
			t.Errorf("staged in %q, want only %s", found, testStagingName)
		}
		return ErrCancelled
	}
	if err := b.update(t); !errors.Is(err, ErrCancelled) || len(b.questions.confirmed) != 1 {
		t.Errorf("update = %v after the confirmations %q, want one", err, b.questions.confirmed)
	}
	b.wantsUntouched(t, before)
}

// The owner mounted what a killed update left, and the server wrote there. The mark is
// still in it, but the data is not of museion.
func TestUpdateKeepsDataInMarkedFolder(t *testing.T) {
	for name, place := range map[string]func(t *testing.T, staging string) string{
		"beside the mark":       func(_ *testing.T, staging string) string { return staging },
		"in the deepest folder": deepestFolder,
	} {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{}.bench(t)
			b.killedUpdate(t)
			folder := place(t, filepath.Join(b.dir, testStagingName))
			database, book := filepath.Join(folder, "museion.db"), filepath.Join(folder, "books", "one.epub")
			addFile(t, database, "SQLite format 3")
			addFile(t, book, "a book")
			b.stopsAtStagingFolder(t)
			b.stopsAtStagingFolder(t) // the first one did not make it a folder of museion
			files := b.files(t)
			if !strings.HasSuffix(files[database], " SQLite format 3") || !strings.HasSuffix(files[book], " a book") {
				t.Errorf("the database is %q and the book %q", files[database], files[book])
			}
			if b.hasStagedSecret(t) {
				t.Error("the secrets of the killed update are still there")
			}
		})
	}
}

// The folder that the mark names is a link to files of the owner, with the names of those
// of an update.
func TestUpdateKeepsWhatALinkInMarkedFolderLeadsTo(t *testing.T) {
	b := downloadCase{}.bench(t)
	b.killedUpdate(t)
	files := deepestFolder(t, filepath.Join(b.dir, testStagingName))
	if err := errors.Join(os.RemoveAll(files), os.Symlink(filepath.Join(b.dir, "mine"), files)); err != nil {
		t.Fatal(err)
	}
	b.addFiles(t, map[string]string{"mine/" + envFile: "MINE=1", "mine/" + composeFile: "mine"})
	before := b.files(t)
	b.stopsAtStagingFolder(t)
	b.wantsUntouched(t, before)
}

func (b *updateBench) stopsAtStagingFolder(t *testing.T) {
	t.Helper()
	err := b.update(t)
	if err == nil || !strings.Contains(err.Error(), testStagingName) || len(b.questions.confirmed) > 0 {
		t.Errorf("update = %v after the confirmations %q, want that it stops at the folder", err, b.questions.confirmed)
	}
}

func deepestFolder(t *testing.T, staging string) string {
	t.Helper()
	deepest := staging
	err := filepath.WalkDir(staging, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			deepest = path
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return deepest
}

// ownerFile is a compose file of the owner. parsed is what compose 2.17.0 and 5.8.1 make of
// its text as data, and is empty for JSON.
type ownerFile struct{ text, parsed string }

// extendsDB is a file whose db extends that of another file, which text names in YAML.
func extendsDB(text, file string) ownerFile {
	return ownerFile{
		text:   "services:\n  db:\n    extends:\n      file: " + text + "\n      service: db\n",
		parsed: `{"services":{"db":{"extends":{"file":"` + file + `","service":"db"}}}}`,
	}
}

func (b *updateBench) addOwnerFiles(t *testing.T, files map[string]ownerFile) {
	t.Helper()
	b.overrides(t, nil)
	b.compose.yaml = map[string]string{}
	for path, file := range files {
		b.addFiles(t, map[string]string{path: file.text})
		if file.parsed != "" {
			b.compose.yaml[strings.TrimSpace(strings.TrimPrefix(file.text, "---\n"))] = file.parsed
		}
	}
}

// A file of the owner that takes in one of the installer reads the old one, so nobody would
// know what the new one makes of it. Compose 5.8.1 takes all of these, and 2.17.0 those with
// extends.
func TestUpdateRefusesFilesThatTakeInOldOnes(t *testing.T) {
	const parsed = `{"services":{"db":{"extends":{"file":"compose.postgres.yaml","service":"db"}}}}`
	for name, files := range map[string]map[string]ownerFile{
		"extends":             {overrideFile: extendsDB("compose.postgres.yaml", "compose.postgres.yaml")},
		"extends with a dot":  {overrideFile: extendsDB("./compose.postgres.yaml # the database", "./compose.postgres.yaml")},
		"extends in JSON":     {overrideFile: {text: parsed}},
		"extends by variable": {overrideFile: extendsDB("compose.${OWN_DB}.yaml", "compose.${OWN_DB}.yaml")},
		"extends by a parent": {overrideFile: extendsDB("../museion/compose.postgres.yaml", "../museion/compose.postgres.yaml")},
		"extends by a link":   {overrideFile: extendsDB("link.yaml", "link.yaml")},
		// Compose 2.17.0 takes ~ in every file, and 5.8.1 in one that another file takes in.
		"extends in the home folder": {overrideFile: extendsDB("~/museion/compose.postgres.yaml", "~/museion/compose.postgres.yaml")},
		"extends beside the home":    {overrideFile: extendsDB("~museion/compose.postgres.yaml", "~museion/compose.postgres.yaml")},
		"extends in a folder called ~": {
			overrideFile: extendsDB("~/link.yaml", "~/link.yaml"), "~/link.yaml": extendsDB("../compose.postgres.yaml", "../compose.postgres.yaml"),
		},
		"another file in the home folder": {
			overrideFile:  extendsDB("own/db.yaml", "own/db.yaml"),
			"own/db.yaml": extendsDB("~/museion/compose.postgres.yaml", "~/museion/compose.postgres.yaml"),
		},
		"extends the server": {overrideFile: {
			"services: {other: {extends: {file: compose.yaml, service: server}}}\n",
			`{"services":{"other":{"extends":{"file":"compose.yaml","service":"server"}}}}`,
		}},
		"a path over two lines": {
			overrideFile: extendsDB("\"compose.post\\\n        gres.yaml\"", "compose.postgres.yaml"),
		},
		"a variable over two lines": {
			overrideFile: extendsDB("\"compose.${OWN_DB\\\n        }.yaml\"", "compose.${OWN_DB}.yaml"),
		},
		"a path with spaces over two lines": {
			overrideFile: extendsDB("my\n        db.yaml", "my db.yaml"),
			"my db.yaml": extendsDB("compose.postgres.yaml", "compose.postgres.yaml"),
		},
		"a key with a question mark": {overrideFile: {
			"services:\n  db:\n    ? extends\n    : {file: compose.postgres.yaml, service: db}\n", parsed,
		}},
		"an escaped key": {overrideFile: {
			"services:\n  db:\n    \"\\x65xtends\": {file: compose.postgres.yaml, service: db}\n", parsed,
		}},
		"a second document": {overrideFile: {
			"---\n" + strings.TrimSpace(extendsDB("compose.postgres.yaml", "").text), parsed,
		}},
		"include":             {overrideFile: {"include: [compose.postgres.yaml]\n", `{"include":["compose.postgres.yaml"]}`}},
		"include with a path": {overrideFile: {"include:\n  - path: compose.postgres.yaml\n", `{"include":[{"path":"compose.postgres.yaml"}]}`}},
		"include over two lines": {overrideFile: {
			"include:\n  - path:\n      - \"compose.post\\\n         gres.yaml\"\n", `{"include":[{"path":["compose.postgres.yaml"]}]}`,
		}},
		"through another file": {
			overrideFile:  extendsDB("own/db.yaml", "own/db.yaml"),
			"own/db.yaml": extendsDB("../compose.postgres.yaml", "../compose.postgres.yaml"),
		},
		"included by another": {
			overrideFile:  {"include: [own/db.yaml]\n", `{"include":["own/db.yaml"]}`},
			"own/db.yaml": {"include: [../compose.postgres.yaml]\n", `{"include":["../compose.postgres.yaml"]}`},
		},
		"with a project directory": {
			overrideFile: {
				"include: [{path: own/db.yaml, project_directory: own/deep}]\n",
				`{"include":[{"path":"own/db.yaml","project_directory":"own/deep"}]}`,
			},
			"own/db.yaml":       extendsDB("../../compose.postgres.yaml", "../../compose.postgres.yaml"),
			"own/deep/one.yaml": {text: "{}"},
		},
		// Its variables can come from another file than .env.
		"another file with variables": {
			overrideFile:  {"include: [own/db.yaml]\n", `{"include":["own/db.yaml"]}`},
			"own/db.yaml": {"include: ['../compose.${KIND}.yaml']\n", `{"include":["../compose.${KIND}.yaml"]}`},
		},
		"another file that compose cannot read": {
			overrideFile:  {"include: [own/db.yaml]\n", `{"include":["own/db.yaml"]}`},
			"own/db.yaml": {text: "include: [\n"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			refusalCase{
				from: "1.2.3", to: "1.3.0", want: []string{"extends or include", overrideFile, testManualSteps},
				prepare: func(t *testing.T, b *updateBench) {
					b.addOwnerFiles(t, files)
					b.addToEnv(t, "OWN_DB=postgres")
					t.Setenv("HOME", filepath.Dir(b.dir))
					if err := os.Symlink(postgresFile, filepath.Join(b.dir, "link.yaml")); err != nil {
						t.Fatal(err)
					}
				},
			}.run(t)
		})
	}
}

func TestUpdateTakesOtherExtends(t *testing.T) {
	for name, files := range map[string]map[string]ownerFile{
		"files of the owner": {
			overrideFile: extendsDB("own.yaml", "own.yaml"),
			"own.yaml": {
				"services: {db: {image: 'pg:${TAG}', extends: {file: base.yaml, service: db}}}\n",
				`{"services":{"db":{"image":"pg:${TAG}","extends":{"file":"base.yaml","service":"db"}}}}`,
			},
			"base.yaml": {"services: {db: {image: 'pg:${TAG}'}}\n", `{"services":{"db":{"image":"pg:${TAG}"}}}`},
		},
		"files that extend each other": {
			overrideFile: extendsDB("own.yaml", "own.yaml"), "own.yaml": extendsDB("compose.override.yaml", "compose.override.yaml"),
		},
		"include of the owner": {
			overrideFile: {"include: [own.yaml]\n", `{"include":["own.yaml"]}`}, "own.yaml": {"services: {}\n", `{"services":{}}`},
		},
		"a file of the owner in the home folder": {
			overrideFile: extendsDB("~/museion/own.yaml", "~/museion/own.yaml"), "own.yaml": {text: "{}"},
		},
		"the same file": {overrideFile: {
			"services: {a: {extends: {service: b}}, b: {image: caddy}, c: {extends: b}}\n",
			`{"services":{"a":{"extends":{"service":"b"}},"b":{"image":"caddy"},"c":{"extends":"b"}}}`,
		}},
		"a volume beside it": {overrideFile: {
			"services: {a: {extends: {service: b}, volumes: ['./compose.yaml:/c:ro', ./compose.yaml]}}\n",
			`{"services":{"a":{"extends":{"service":"b"},"volumes":["./compose.yaml:/c:ro","./compose.yaml"]}}}`,
		}},
		"only a comment": {overrideFile: {"# extends: {file: compose.yaml}\n", "null"}},
		"nothing":        {overrideFile: {text: ""}},
	} {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{}.bench(t)
			b.addOwnerFiles(t, files)
			t.Setenv("HOME", filepath.Dir(b.dir))
			b.questions.confirm = func() error { return ErrCancelled }
			before := b.files(t)
			if err := b.update(t); !errors.Is(err, ErrCancelled) || len(b.questions.confirmed) != 1 {
				t.Errorf("update = %v after the confirmations %q, want one", err, b.questions.confirmed)
			}
			b.wantsUntouched(t, before)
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
				image := file + ":${MUSEION_VERSION}"
				if i == 0 {
					images = []string{file + ":1.3.0", testNewImage}
				}
				project := fakeProject{Services: map[string]fakeService{"proxy": {Image: image}}}
				if err := writeFile(b.dir, file, []byte(project.text())); err != nil {
					t.Fatal(err)
				}
			}
			b.wantsServerDuringDownloads(t)
			err := b.update(t)
			slices.Sort(b.compose.pulled)
			if !slices.Equal(b.compose.pulled, images) {
				t.Errorf("downloaded %q, want %q; update = %v", b.compose.pulled, images, err)
			}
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
			b.wantsServerDuringDownloads(t)
			err := b.update(t)
			slices.Sort(b.compose.pulled)
			if want := []string{testNewImage, newImages.rustfs}; !slices.Equal(b.compose.pulled, want) {
				t.Errorf("downloaded %q, want %q; update = %v", b.compose.pulled, want, err)
			}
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
			want:     []string{testNewImage},
		},
		"a service of the owner": {
			answers: useSQLite, override: map[string]fakeService{"proxy": {Image: "caddy:2"}},
			want: []string{testNewImage},
		},
		"a service of the owner with the version": {
			answers: useSQLite, override: map[string]fakeService{"proxy": {Image: "proxy:${MUSEION_VERSION}"}},
			want: []string{testNewImage, "proxy:1.3.0"},
		},
		"a service of the owner with the version, here already": {
			answers: useSQLite, override: map[string]fakeService{"proxy": {Image: "proxy:${MUSEION_VERSION}"}},
			prepare: func(b *updateBench) { b.compose.local = []string{"proxy:1.3.0"} },
			want:    []string{testNewImage},
		},
		"services that are built": {
			override: map[string]fakeService{
				"proxy": {Image: "proxy:${MUSEION_VERSION}", Build: "proxy"}, "worker": {Build: "worker"},
				"db": {Build: "db"}, "server": {Build: "server"},
			},
			want: nil, // migrate runs the image that is built for the server
		},
		"a built image that another service of the owner runs": {
			answers: useSQLite, override: map[string]fakeService{
				"proxy": {Image: "proxy:${MUSEION_VERSION}", Build: "proxy"}, "worker": {Image: "proxy:${MUSEION_VERSION}"},
			},
			want: []string{testNewImage},
		},
		"a built image that another service of the release runs": {
			answers: useRustFS, override: map[string]fakeService{"rustfs": {Build: "rustfs"}},
			want: []string{testNewImage},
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
	b.questions.confirm, b.questions.hasBackup = func() error { return nil }, nil
	return b
}

// wantsServerDuringDownloads makes the update fail the test if the old server does not run
// on its files, as they are now, while an image is downloaded.
func (b *updateBench) wantsServerDuringDownloads(t *testing.T) {
	t.Helper()
	before := b.files(t)
	b.compose.onPull = func(image string) error {
		if len(b.questions.confirmed) != 1 {
			t.Errorf("downloads %s after the confirmations %q, want one", image, b.questions.confirmed)
		}
		b.wantsOnlyDownloads(t, before, testLockName, testStagingName+"*")
		return nil
	}
}

func TestUpdateDownloadsTheNewImages(t *testing.T) {
	for name, tc := range downloadCases() {
		t.Run(name, func(t *testing.T) {
			b := tc.bench(t)
			b.wantsServerDuringDownloads(t)
			err := b.update(t)
			slices.Sort(b.compose.pulled)
			if !slices.Equal(b.compose.pulled, tc.want) {
				t.Errorf("downloaded %q, want %q; update = %v after docker %q", b.compose.pulled, tc.want, err, b.docker.calls)
			}
		})
	}
}

// An image that is only on this machine is in no registry.
func TestUpdateLeavesTheImagesOfTheOwner(t *testing.T) {
	b := downloadCase{override: map[string]fakeService{"proxy": {Image: "proxy:mine"}, "db": {Image: "db:mine"}}}.bench(t)
	before := b.files(t)
	b.compose.onPull = func(image string) error {
		b.wantsOnlyDownloads(t, before, testLockName, testStagingName+"*")
		if strings.HasSuffix(image, ":mine") {
			return errors.New("pull access denied for " + image)
		}
		return nil
	}
	if err := b.update(t); err != nil && strings.Contains(err.Error(), "download") {
		t.Errorf("update = %v, want that the download worked", err)
	}
	if want := []string{testNewImage}; !slices.Equal(b.compose.pulled, want) {
		t.Errorf("downloaded %q, want %q", b.compose.pulled, want)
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
