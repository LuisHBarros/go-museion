//go:build installtest

package installer

import (
	"bytes"
	"context"
	"database/sql"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	_ "modernc.org/sqlite"
)

// The versions of the update cases. No release exists yet, so both are the image of itImage:
// what tells the old version from the new one is its tag, the comment in its compose files,
// and the last migration, which is rolled back.
const (
	itOld = "0.0.1"
	itNew = "0.0.2"

	itNewComment = "\n# of version " + itNew + "\n"
	itOwnLines   = "# mine\nOWN_LINE='kept as it is' # a comment\n"
)

// itTagVersions tags the image as both versions, until all cases have ended.
func itTagVersions(t *testing.T) {
	t.Helper()
	for _, version := range []string{itOld, itNew} {
		image := testImage + ":" + version
		if id := strings.TrimSpace(itDocker(t, "image", "ls", "-q", image)); id != "" {
			t.Fatalf("there is an image %s, %s, that this test did not make: if nothing needs it, as after a test that was"+
				" killed, run docker image rm %s", image, id, image)
		}
		itDocker(t, "tag", itImage, image)
		t.Cleanup(func() { // after the clean-up of the cases, which run in parallel
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Minute)
			defer cancel()
			if out, err := exec.CommandContext(ctx, "docker", "image", "rm", image).CombinedOutput(); err != nil {
				t.Errorf("remove the tag %s: %v: %s", image, err, out)
			}
		})
	}
}

// ---- the cases ----

func itUpdateSQLite(t *testing.T) {
	itUpdate(t, itAnswers(t, itFolder(t, "up-sqlite"), database{Driver: driverSQLite}))
}

func itUpdateContainerDB(t *testing.T, driver string) {
	itUpdate(t, itAnswers(t, itFolder(t, "up-"+driver), database{Driver: driver}))
}

func itUpdateExistingPostgres(t *testing.T) {
	const password = `p4ss "double" $HOME # end\`
	port := itStartPostgres(t, itGateway(t), password)
	itUpdate(t, itAnswers(t, itFolder(t, "up-extpg"), database{
		Driver: driverPostgres, External: true,
		Host: "localhost", Port: port, Name: "museion", User: "museion", Password: password,
	}))
}

// itUpdateRustFSInFolder has the database in a folder of this machine, and the books in RustFS.
func itUpdateRustFSInFolder(t *testing.T) {
	data := itTempDir(t, "data")
	a := itAnswers(t, itFolder(t, "up-rustdir"), database{Driver: driverSQLite})
	a.DataDir, a.S3 = data, itRustFS(t, rustfsFolder(data))
	itUpdate(t, a)
	itCheckObjectsOfRustFS(t, a.Dir)
	itCheckFilesOwner(t, data)
}

// itUpdate installs the old version with a, and updates it.
func itUpdate(t *testing.T, a answers) {
	itMustInstall(t, &itQuestions{t: t, dir: a.Dir, version: itOld, onSettings: itUse(a)})
	itUpload(t, a.Port, itCheckServer(t, a))
	itOwnerChanges(t, a.Dir)
	itCheckRuns(t, a.Dir, itOld)
	itCompose(t, a.Dir, "stop", "server")
	itMigrate(t, a.Dir, "down", "1")
	migrations := itMigrate(t, a.Dir, "status")
	pending := len(migrations) - 1
	if pending < 1 || !itApplied(migrations[:pending]) || !strings.HasPrefix(migrations[pending], "pending ") {
		t.Fatalf("the migrations before the update are %q, want that only the last one is pending", migrations)
	}
	before := itFiles(t, a.Dir)

	out := itMustUpdate(t, a)

	itCheckRuns(t, a.Dir, itNew)
	if after := itMigrate(t, a.Dir, "status"); len(after) != len(migrations) || !itApplied(after) {
		t.Errorf("the migrations after the update are %q, want that all are applied", after)
	}
	itCheckBook(t, a.Port, itCheckServer(t, a))
	itCheckNewFiles(t, a.Dir, before)
	itCheckVolumeNames(t, projectName(a.Dir))
	folder := itCheckBackup(t, a.Dir, before)
	itCheckBackupOfDatabase(t, a, folder, itMigrationNumber(t, migrations[pending-1]))
	if !strings.Contains(out, "Version "+itNew+" is running") || !strings.Contains(out, folder) {
		t.Errorf("the output does not name the version and the backup %s:\n%s", folder, out)
	}
	for _, key := range []string{"SETUP_TOKEN", "DB_PASSWORD", "AWS_SECRET_ACCESS_KEY"} {
		if secret := itEnv(t, a.Dir, key); secret != "" {
			itCheckSecrets(t, out, secret)
		}
	}
	itCheckSecrets(t, out, itPassword)
}

// itOwnerChanges adds lines to .env and, if the installer made no override, one of the owner.
func itOwnerChanges(t *testing.T, dir string) {
	t.Helper()
	override := filepath.Join(dir, overrideFile)
	if !exists(override) {
		if err := os.WriteFile(override, []byte("services: {server: {labels: {mine: kept}}} # mine\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := setEnv(dir, map[string]string{"COMPOSE_FILE": itEnv(t, dir, "COMPOSE_FILE") + ":" + overrideFile}); err != nil {
			t.Fatal(err)
		}
	}
	env := filepath.Join(dir, envFile)
	if err := os.WriteFile(env, []byte(itRead(t, env)+itOwnLines), 0o600); err != nil {
		t.Fatal(err)
	}
}

// itNewFiles are the compose files of the new version.
func itNewFiles(t *testing.T) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range []string{composeFile, postgresFile, mysqlFile, rustfsFile} {
		files[name] = &fstest.MapFile{Data: []byte(itRead(t, filepath.Join("../..", name)) + itNewComment)}
	}
	return files
}

// itMustUpdate runs the update to the new version, and returns what it printed.
func itMustUpdate(t *testing.T, a answers) string {
	t.Helper()
	// More than docker waits for the server.
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	q := &fakeUpdateQuestions{dir: a.Dir, confirm: func() error { return nil }}
	var out bytes.Buffer
	in := &installer{
		opts:      Options{Version: itNew, Compose: itNewFiles(t), Out: &out},
		askUpdate: q,
		runner:    &terminalRunner{out: &out},
		out:       newPrinter(&out),
	}
	if err := in.update(ctx); err != nil {
		t.Fatalf("the update failed: %v\n%s", err, &out)
	}
	if want := [][3]string{{a.Dir, itOld, itNew}}; !slices.Equal(q.confirmed, want) {
		t.Errorf("asked to confirm %q, want %q", q.confirmed, want)
	}
	if asked := q.asked == 1; asked != a.DB.External || q.asked > 1 {
		t.Errorf("asked %d times whether there is a backup, and the database server is of the owner: %v", q.asked, a.DB.External)
	}
	return out.String()
}

// ---- the checks ----

// itCheckRuns fails unless the server runs the version and is healthy.
func itCheckRuns(t *testing.T, dir, version string) {
	t.Helper()
	got := strings.TrimSpace(itDocker(t, "inspect", "-f", "{{.Config.Image}} {{.State.Health.Status}}", itServerID(t, dir)))
	if want := testImage + ":" + version + " healthy"; got != want {
		t.Errorf("the server is %q, want %q", got, want)
	}
}

var itMigration = regexp.MustCompile(`(?m)^(?:applied|pending|unfinished|unknown)\b.* \d{4}\S*$`)

// itMigrate runs the command migrate in a container of its own, and returns its lines about
// migrations. Compose writes others between them.
func itMigrate(t *testing.T, dir string, args ...string) []string {
	t.Helper()
	out := itCompose(t, dir, append([]string{"run", "--rm", "-T", "migrate", "migrate"}, args...)...)
	return itMigration.FindAllString(out, -1)
}

func itApplied(migrations []string) bool {
	return !slices.ContainsFunc(migrations, func(line string) bool { return !strings.HasPrefix(line, "applied ") })
}

// itMigrationNumber is that of a line such as "applied 0019_sliding_sessions".
func itMigrationNumber(t *testing.T, line string) string {
	t.Helper()
	_, name, _ := strings.Cut(line, " ")
	number, _, _ := strings.Cut(name, "_")
	n, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("no number in %q: %v", line, err)
	}
	return strconv.Itoa(n)
}

// itFiles are the files in the installation folder, and the names of its folders. Those of the
// backups are left out.
func itFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		switch {
		case !e.IsDir():
			files[e.Name()] = itRead(t, filepath.Join(dir, e.Name()))
		case e.Name() != backupsDir:
			files[e.Name()] = "a folder"
		}
	}
	return files
}

// itCheckNewFiles fails unless only the compose files of the installer and the version in .env
// are new, and the override still counts.
func itCheckNewFiles(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	itCheckEnvMode(t, dir)
	after, release := itFiles(t, dir), itNewFiles(t)
	for name, content := range after {
		old, was := before[name]
		want := old
		if file, ok := release[name]; ok {
			want = string(file.Data)
		}
		if name == envFile {
			want = strings.Replace(old, versionKey+"="+itOld+"\n", versionKey+"="+itNew+"\n", 1)
		}
		if !was || content != want {
			t.Errorf("%s was there before: %v; it has now\n%s\nwant\n%s", name, was, content, want)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			t.Errorf("%s is gone", name)
		}
	}
	if !strings.Contains(after[envFile], itOwnLines) {
		t.Error("the lines of the owner in .env are gone")
	}
	label := strings.TrimSpace(itDocker(t, "inspect", "-f", `{{index .Config.Labels "mine"}}`, itServerID(t, dir)))
	if strings.Contains(before[overrideFile], "mine: kept") && label != "kept" {
		t.Error("the new server does not have what the override of the owner says")
	}
}

// itCheckBackup fails unless there is one backup, which only this user can read, with all files
// as they were before. It returns its folder.
func itCheckBackup(t *testing.T, dir string, before map[string]string) string {
	t.Helper()
	root := filepath.Join(dir, backupsDir)
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the backups are %v, %v; want one", entries, err)
	}
	if name := entries[0].Name(); !regexp.MustCompile(`^0\.0\.1-to-0\.0\.2-\d{8}T\d{6}Z$`).MatchString(name) {
		t.Errorf("the backup is called %s, want both versions and the time", name)
	}
	folder := filepath.Join(root, entries[0].Name())
	files := itFiles(t, folder)
	for name, content := range before {
		if files[name] != content {
			t.Errorf("%s of the backup is\n%s\nwant\n%s", name, files[name], content)
		}
	}
	err = filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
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
	return folder
}

// itBackupQuery is the number of accounts of itAnswers and of books, and the last migration.
const itBackupQuery = `SELECT (SELECT COUNT(*) FROM users WHERE username = 'owner' AND email = 'owner@example.com'),
 (SELECT COUNT(*) FROM books), (SELECT MAX(version) FROM schema_migrations)`

// itCheckBackupOfDatabase restores the database of the backup beside the one of the
// installation: it must have the account, the book and, as before the update, migration as the
// last one.
func itCheckBackupOfDatabase(t *testing.T, a answers, folder, migration string) {
	t.Helper()
	var got []string
	switch dump := filepath.Join(folder, dumpBackup); {
	case a.DB.External:
		for _, name := range []string{dumpBackup, sqliteBackup} {
			if exists(filepath.Join(folder, name)) {
				t.Errorf("the backup has %s, and the database server is of the owner", name)
			}
		}
		return
	case a.DB.Driver == driverSQLite:
		got = itQuerySQLite(t, filepath.Join(folder, sqliteBackup))
	case a.DB.Driver == driverPostgres:
		itInDatabase(t, a.Dir, "", "createdb", "-U", "museion", "restored")
		psql := []string{"psql", "-U", "museion", "-d", "restored", "-v", "ON_ERROR_STOP=1", "-q", "-t", "-A", "-F", " "}
		itInDatabase(t, a.Dir, itRead(t, dump), psql...)
		got = strings.Fields(itInDatabase(t, a.Dir, itBackupQuery, psql...))
	case a.DB.Driver == driverMySQL:
		mysql := []string{"sh", "-c", `MYSQL_PWD=$MYSQL_ROOT_PASSWORD exec mysql -u root --batch --skip-column-names "$@"`, "sh"}
		itInDatabase(t, a.Dir, "CREATE DATABASE restored", mysql...)
		mysql = append(mysql, "restored")
		itInDatabase(t, a.Dir, itRead(t, dump), mysql...)
		got = strings.Fields(itInDatabase(t, a.Dir, itBackupQuery, mysql...))
	}
	if want := []string{"1", "1", migration}; !slices.Equal(got, want) {
		t.Errorf("the backup has %q accounts, books and as its last migration, want %q", got, want)
	}
}

// itQuerySQLite asks a copy of the file: SQLite can write beside the one that it opens.
func itQuerySQLite(t *testing.T, file string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), sqliteBackup)
	for _, suffix := range []string{"", "-journal", "-wal"} {
		if exists(file + suffix) {
			itCopy(t, file+suffix, path+suffix)
		}
	}
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	got := make([]string, 3)
	if err := conn.QueryRowContext(t.Context(), itBackupQuery).Scan(&got[0], &got[1], &got[2]); err != nil {
		t.Fatalf("read the backup of the database: %v", err)
	}
	return got
}

// itInDatabase runs a command in the container of the database with the input, and returns what
// it prints.
func itInDatabase(t *testing.T, dir, input string, command ...string) string {
	t.Helper()
	cmd := itComposeCommand(t.Context(), dir, append([]string{"exec", "-T", "db"}, command...)...)
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stderr = strings.NewReader(input), &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s in the container of the database: %v: %s", command[0], err, &stderr)
	}
	return string(out)
}
