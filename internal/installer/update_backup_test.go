package installer

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const testBackupsName = "update-backups"

var backupName = regexp.MustCompile(`^1\.2\.3-to-1\.3\.0-\d[\w.-]*$`)

// backups has the files of each finished backup, by the name of its folder and their path
// in it. What an update has not finished has .partial in its path.
func (b *updateBench) backups(t *testing.T) map[string]map[string]string {
	t.Helper()
	found := map[string]map[string]string{}
	root := filepath.Join(b.dir, testBackupsName)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == root {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.Contains(rel, ".partial") {
			return err
		}
		data, err := os.ReadFile(path)
		folder, name, _ := strings.Cut(rel, string(filepath.Separator))
		if found[folder] == nil {
			found[folder] = map[string]string{}
		}
		found[folder][name] = string(data)
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return found
}

// wantsSameFiles fails if a file of the installation is not as before. An update may have
// its own beside them.
func (b *updateBench) wantsSameFiles(t *testing.T, before map[string]string) {
	t.Helper()
	after := b.files(t, testLockName, testStagingName+"*", testBackupsName)
	if !maps.Equal(before, after) {
		t.Errorf("the files changed:\n%q\nwant\n%q", after, before)
	}
}

// wantsOldServer fails unless the installation is as before, and runs, without a backup
// that looks finished.
func (b *updateBench) wantsOldServer(t *testing.T, before map[string]string) {
	t.Helper()
	b.wantsSameFiles(t, before)
	if !b.compose.runs("server") || b.compose.image("server") != testOldImage {
		t.Errorf("the server runs: %v, with %s; want that it runs with %s; docker %q",
			b.compose.runs("server"), b.compose.image("server"), testOldImage, b.docker.calls)
	}
	if staged := b.stagingFolders(t); len(staged) > 0 {
		t.Errorf("left %q", staged)
	}
}

type backupCase struct {
	answers  func(*answers)
	override map[string]fakeService
	prepare  func(t *testing.T, b *updateBench)
	files    []string // of the installation, besides .env and compose.yaml
	// database has the files of the database in the backup, by what follows the name of the
	// first one. It is empty for a database server of the owner.
	database map[string]string
}

func (tc backupCase) bench(t *testing.T) *updateBench {
	t.Helper()
	b := downloadCase{answers: tc.answers, override: tc.override}.bench(t)
	if tc.prepare != nil {
		tc.prepare(t, b)
	}
	return b
}

// ownServer is an override with a database server that the installer did not start.
func ownServer() map[string]fakeService {
	service := fakeService{Environment: map[string]string{"DB_DRIVER": "postgres", "DB_HOST": "pg.example.com"}}
	return map[string]fakeService{"server": service, "migrate": service}
}

func backupCases() map[string]backupCase {
	sqliteWithLog := map[string]string{
		"": testSQLite, "-journal": "what half a change replaced", "-wal": "the last changes", "-shm": "their index",
	}
	renamed := fakeService{Environment: map[string]string{"DB_NAME": "/data/books.db"}}
	return map[string]backupCase{
		"PostgreSQL": {files: []string{postgresFile}, database: map[string]string{"": testPostgresDump}},
		"MySQL":      {answers: useMySQL, files: []string{mysqlFile}, database: map[string]string{"": testMySQLDump}},
		"SQLite":     {answers: useSQLite, database: map[string]string{"": testSQLite}},
		// The server was killed, so it did not put its log into the database.
		"SQLite with its log": {answers: useSQLite, database: sqliteWithLog, prepare: func(_ *testing.T, b *updateBench) {
			for suffix, content := range sqliteWithLog {
				b.compose.data[testSQLitePath+suffix] = content
			}
		}},
		"SQLite with another name": {
			answers: useSQLite, override: map[string]fakeService{"server": renamed, "migrate": renamed},
			files: []string{overrideFile}, database: map[string]string{"": testSQLite + " and more"},
			prepare: func(_ *testing.T, b *updateBench) { b.compose.data["/data/books.db"] = testSQLite + " and more" },
		},
		"RustFS": {answers: useRustFS, files: []string{rustfsFile}, database: map[string]string{"": testSQLite}},
		"a server of the owner": {
			answers: useSQLite, override: ownServer(), files: []string{overrideFile},
		},
		"a server of the owner beside the container": {
			override: ownServer(), files: []string{postgresFile, overrideFile},
		},
		"files with the same name": {
			files:    []string{postgresFile, "own/more.yaml", "other/more.yaml"},
			database: map[string]string{"": testPostgresDump},
			prepare: func(t *testing.T, b *updateBench) {
				t.Helper()
				b.addFiles(t, map[string]string{
					"own/more.yaml":   `{"services":{"proxy":{"image":"caddy:2"}}}`,
					"other/more.yaml": `{"services":{"mail":{"image":"postfix:3"}}}`,
				})
				b.setEnv(t, "COMPOSE_FILE", b.env(t, "COMPOSE_FILE")+":own/more.yaml:other/more.yaml")
			},
		},
	}
}

func TestUpdateBacksUp(t *testing.T) {
	for name, tc := range backupCases() {
		t.Run(name, func(t *testing.T) {
			b := tc.bench(t)
			before := b.files(t)
			kept := b.contents(t, append([]string{envFile, composeFile}, tc.files...))
			b.compose.during = func() {
				b.wantsSameFiles(t, before)
				if found := b.backups(t); len(found) > 0 {
					t.Errorf("the backup looks finished before it is: %q", found)
				}
			}
			err := b.update(t)
			found := b.backups(t)
			if len(found) != 1 {
				t.Fatalf("the backups are %q, want one; update = %v after docker %q", found, err, b.docker.calls)
			}
			for folder, files := range found {
				b.wantsPrivate(t, folder)
				b.wantsSaid(t, err, folder)
				wantsContents(t, files, kept)
				wantsDatabase(t, files, tc.database)
			}
			b.wantsCarefulDocker(t, len(tc.database) == 0)
		})
	}
}

// contents are those of the files of the installation in names.
func (b *updateBench) contents(t *testing.T, names []string) (contents []string) {
	t.Helper()
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(b.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		contents = append(contents, string(data))
	}
	return contents
}

func (b *updateBench) wantsSaid(t *testing.T, err error, want string) {
	t.Helper()
	if said := b.said(err); !strings.Contains(said, want) {
		t.Errorf("said %q, want %q in it", said, want)
	}
}

// wantsPrivate fails if others can read the backup.
func (b *updateBench) wantsPrivate(t *testing.T, folder string) {
	t.Helper()
	if !backupName.MatchString(folder) {
		t.Errorf("the backup folder is %q, want both versions and the time", folder)
	}
	err := filepath.WalkDir(filepath.Join(b.dir, testBackupsName, folder), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err == nil && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has the mode %s, want that only its owner can read it", path, info.Mode())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func wantsContents(t *testing.T, files map[string]string, want []string) {
	t.Helper()
	contents := slices.Collect(maps.Values(files))
	for _, content := range want {
		if !slices.Contains(contents, content) {
			t.Errorf("the backup has %q, want also a file with %q", files, content)
		}
	}
}

// wantsDatabase fails unless the files of the database are there with the names that they
// need beside each other.
func wantsDatabase(t *testing.T, files, want map[string]string) {
	t.Helper()
	if len(want) == 0 {
		return
	}
	for name, content := range files {
		if content != want[""] {
			continue
		}
		for suffix, content := range want {
			if files[name+suffix] != content {
				t.Errorf("%s of the backup is %q, want %q", name+suffix, files[name+suffix], content)
			}
		}
		return
	}
	t.Errorf("the backup has %q, want also the database %q", files, want[""])
}

// wantsCarefulDocker fails if the server ran during the backup or does not run now. Only a
// server of the owner is left to them.
func (b *updateBench) wantsCarefulDocker(t *testing.T, ownServer bool) {
	t.Helper()
	if len(b.compose.hot) > 0 {
		t.Errorf("backed up %q while the server ran", b.compose.hot)
	}
	if !b.compose.runs("server") {
		t.Errorf("the server does not run after docker %q", b.docker.calls)
	}
	if staged := b.stagingFolders(t); len(staged) > 0 {
		t.Errorf("left %q", staged)
	}
	if left := len(b.compose.backedUp) == 0; left != ownServer {
		t.Errorf("backed up %q, and the database server is of the owner: %v", b.compose.backedUp, ownServer)
	}
	if asked := b.questions.asked == 1; asked != ownServer || b.questions.asked > 1 {
		t.Errorf("asked %d times for a backup, and the database server is of the owner: %v", b.questions.asked, ownServer)
	}
}

// wantsNothingLost fails if docker was told to remove a volume. A container that the update
// made can go.
func (b *updateBench) wantsNothingLost(t *testing.T) {
	t.Helper()
	for _, call := range b.docker.calls {
		words := strings.Fields(call)
		removes := slices.Contains(words, "rm") && hasFlag(words, "-v", "--volumes", "volume")
		if removes || hasFlag(words, "down", "prune", "--renew-anon-volumes", "-V") {
			t.Errorf("ran docker %s", call)
		}
	}
}

// Without a backup of their database server, not even an image is downloaded.
func TestUpdateStopsWithoutABackupOfTheOwner(t *testing.T) {
	for name, answers := range map[string]func(*answers){
		"SQLite before": useSQLite, "beside the container": func(*answers) {},
	} {
		t.Run(name, func(t *testing.T) {
			b := backupCase{answers: answers, override: ownServer()}.bench(t)
			b.questions.hasBackup = ErrCancelled
			before := b.files(t)
			if err := b.update(t); !errors.Is(err, ErrCancelled) || b.questions.asked != 1 {
				t.Errorf("update = %v after %d questions about the backup, want ErrCancelled after one", err, b.questions.asked)
			}
			b.wantsUntouched(t, before)
		})
	}
}

func TestUpdateKeepsEarlierBackups(t *testing.T) {
	b := downloadCase{}.bench(t)
	const earlier = "1.2.3-to-1.3.0-20261230T120000Z"
	b.addFiles(t, map[string]string{
		testBackupsName + "/" + earlier + "/museion.sql": "the only good one",
		testBackupsName + "/" + earlier + "/" + envFile:  "MUSEION_VERSION=1.2.3",
	})
	want := b.backups(t)
	err := b.update(t)
	first := b.backups(t)
	if len(first) != 2 || !maps.Equal(first[earlier], want[earlier]) {
		t.Fatalf("the backups are %q, want a new one beside %q; update = %v", first, want, err)
	}
	// At once, so in the same second. The user went back by hand, as a finished update has
	// nothing left to do.
	b.setEnv(t, "MUSEION_VERSION", "1.2.3")
	b.compose.onDump = func(w io.Writer) error {
		_, err := io.WriteString(w, strings.Replace(testPostgresDump, "Dom Casmurro", "Quincas Borba", 1))
		return err
	}
	err = b.update(t)
	after := b.backups(t)
	if len(after) != 3 {
		t.Errorf("the backups are %q, want a third one; the second update = %v", after, err)
	}
	for folder, files := range first {
		if !maps.Equal(after[folder], files) {
			t.Errorf("the backup %s is now %q, want %q; the second update = %v", folder, after[folder], files, err)
		}
	}
}

type backupFailure struct {
	name    string
	answers func(*answers)
	prepare func(t *testing.T, b *updateBench)
	want    string // in the error
}

// dumps makes the database give text as its dump, and docker end with err.
func dumps(text string, err error) func(*testing.T, *updateBench) {
	return func(_ *testing.T, b *updateBench) {
		b.compose.onDump = func(w io.Writer) error {
			_, writeErr := io.WriteString(w, text)
			return errors.Join(writeErr, err)
		}
	}
}

// copyFails makes the copy of the path end with an error.
func copyFails(path string) func(*testing.T, *updateBench) {
	return func(_ *testing.T, b *updateBench) {
		b.compose.data[path] = testSQLite
		b.compose.onCopy = func(copied string) error {
			if copied == path {
				return errors.New("no space left on device")
			}
			return nil
		}
	}
}

func holds(content string) func(*testing.T, *updateBench) {
	return func(_ *testing.T, b *updateBench) { b.compose.data[testSQLitePath] = content }
}

const testBook = "/data/books/one.epub"

// booksWithout makes the server have a book, and content as its database, or none if that
// is nil: something was lost, so this is no empty installation.
func booksWithout(content *string) func(*testing.T, *updateBench) {
	return func(_ *testing.T, b *updateBench) {
		b.compose.data = map[string]string{testBook: "a book"}
		if content != nil {
			b.compose.data[testSQLitePath] = *content
		}
	}
}

func backupFailures() []backupFailure {
	postgres := func(*answers) {}
	cutPostgres := strings.TrimSuffix(testPostgresDump, testPostgresEnd)
	cutMySQL := strings.TrimSuffix(testMySQLDump, testMySQLEnd)
	return []backupFailure{
		{"the server does not stop", postgres, func(_ *testing.T, b *updateBench) {
			b.compose.onStop = func() error { return errors.New("permission denied") }
		}, "permission denied"},
		{"no folder for backups", postgres, func(t *testing.T, b *updateBench) {
			b.addFiles(t, map[string]string{testBackupsName: "mine"})
		}, testBackupsName},
		{"PostgreSQL fails", postgres, dumps(cutPostgres, errors.New("connection lost")), "connection lost"},
		{"PostgreSQL fails at the end", postgres, dumps(testPostgresDump, errors.New("connection lost")), "connection lost"},
		{"PostgreSQL gives nothing", postgres, dumps("", nil), "backup"},
		{"PostgreSQL is cut", postgres, dumps(cutPostgres, nil), "backup"},
		{"PostgreSQL is cut after a book with the words of the end", postgres, dumps(
			strings.Replace(cutPostgres, "Dom Casmurro\n\\.\n\n", "PostgreSQL database dump complete\n", 1), nil), "backup"},
		{"MySQL fails", useMySQL, dumps(cutMySQL, errors.New("connection lost")), "connection lost"},
		{"MySQL is cut", useMySQL, dumps(cutMySQL, nil), "backup"},
		{"MySQL is cut after a book with the words of the end", useMySQL, dumps(
			strings.Replace(cutMySQL, "Dom Casmurro');\n\n", "Dump completed on", 1), nil), "backup"},
		{"SQLite is not copied", useSQLite, copyFails(testSQLitePath), "no space left on device"},
		{"SQLite is not there", useSQLite, booksWithout(nil), "backup"},
		{"SQLite is empty", useSQLite, booksWithout(new(string)), "backup"},
		{"SQLite is another file", useSQLite, holds("not a database"), "backup"},
		// Only a log that is not there may be missing in the backup.
		{"the log of SQLite is not copied", useSQLite, copyFails(testSQLitePath + "-wal"), "no space left on device"},
	}
}

func TestUpdateBackupFails(t *testing.T) {
	for _, tc := range backupFailures() {
		t.Run(tc.name, func(t *testing.T) {
			b := backupCase{answers: tc.answers, prepare: tc.prepare}.bench(t)
			before := b.files(t, testBackupsName)
			err := b.update(t)
			if err == nil || errors.Is(err, ErrCancelled) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("update = %v, want an error with %q", err, tc.want)
			}
			b.wantsOldServer(t, before)
			if found := b.backups(t); len(found) > 0 {
				t.Errorf("the backup looks finished: %q", found)
			}
		})
	}
}

// The user must know both why there is no update and that the server does not run.
func TestUpdateSaysThatTheOldServerDoesNotStart(t *testing.T) {
	b := backupCase{prepare: dumps("", errors.New("connection lost"))}.bench(t)
	refused := errors.New("port is already allocated")
	b.compose.onStart = func(string) error { return refused }
	before := b.files(t)
	err := b.update(t)
	for _, want := range []string{"connection lost", refused.Error()} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("update = %v, want an error with %q", err, want)
		}
	}
	b.wantsSameFiles(t, before)
}

func TestUpdateBackupInterrupted(t *testing.T) {
	for name, tc := range map[string]struct {
		answers  func(*answers)
		prepare  func(b *updateBench, interrupt func() error)
		finished bool // the backup may look finished, because it is
	}{
		"while the server stops": {func(*answers) {}, func(b *updateBench, interrupt func() error) {
			b.compose.onStop = interrupt
		}, false},
		"during the dump": {func(*answers) {}, func(b *updateBench, interrupt func() error) {
			b.compose.onDump = func(w io.Writer) error {
				_, err := io.WriteString(w, "--\n-- PostgreSQL database dump\n")
				return errors.Join(err, interrupt())
			}
		}, false},
		"as the dump ends": {func(*answers) {}, func(b *updateBench, interrupt func() error) {
			b.compose.onDump = func(w io.Writer) error {
				_ = interrupt() // docker had already ended well
				_, err := io.WriteString(w, testPostgresDump)
				return err
			}
		}, true},
		"during the copy of SQLite": {useSQLite, func(b *updateBench, interrupt func() error) {
			b.compose.onCopy = func(string) error { return interrupt() }
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := backupCase{answers: tc.answers}.bench(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			tc.prepare(b, func() error { cancel(); return context.Canceled })
			before := b.files(t)
			if err := b.updateWith(ctx, t); !errors.Is(err, ErrCancelled) || ctx.Err() == nil {
				t.Errorf("update = %v, and it was interrupted: %v; want ErrCancelled after that", err, ctx.Err() != nil)
			}
			b.wantsOldServer(t, before)
			if found := b.backups(t); len(found) > 0 && !tc.finished {
				t.Errorf("the backup looks finished: %q", found)
			}
		})
	}
}
