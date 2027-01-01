//go:build installtest

// The end-to-end test of the installer: it runs the real flow against the real Docker,
// with prepared answers instead of the terminal. It needs the image
// ghcr.io/luishbarros/go-museion:install-test; see the install-test target of the Makefile.
package installer

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	itVersion  = "install-test"
	itImage    = testImage + ":" + itVersion
	itPassword = "Install-test-1!" // the account's
	itSample   = "../../bruno/samples/sample.cbz"
	// itRustKey and itRustSecret are those of the README, under Development.
	itRustKey    = "museion"
	itRustSecret = "museion-secret"
	itReady      = 2 * time.Minute
)

func TestInstall(t *testing.T) {
	run := map[string]func(*testing.T){
		"sqlite":          itSQLite,
		driverPostgres:    func(t *testing.T) { itContainerDB(t, driverPostgres) },
		driverMySQL:       func(t *testing.T) { itContainerDB(t, driverMySQL) },
		existingPostgres:  itExistingPostgres,
		"rustfs":          itRustFSInCompose,
		"rustfs-folder":   itRustFSInFolder,
		"existing-rustfs": itExistingRustFS,

		updatePrefix + "sqlite":            itUpdateSQLite,
		updatePrefix + "postgres":          func(t *testing.T) { itUpdateContainerDB(t, driverPostgres) },
		updatePrefix + "mysql":             func(t *testing.T) { itUpdateContainerDB(t, driverMySQL) },
		updatePrefix + "existing-postgres": itUpdateExistingPostgres,
		updatePrefix + "rustfs-folder":     itUpdateRustFSInFolder,
	}
	if names := slices.Sorted(maps.Keys(run)); !slices.Equal(names, slices.Sorted(slices.Values(installCases))) {
		t.Fatalf("the cases are %q, want those of installCases, %q", names, installCases)
	}
	cases := installCases
	if only := os.Getenv("INSTALL_CASE"); only != "" {
		if !slices.Contains(installCases, only) {
			t.Fatalf("unknown INSTALL_CASE %q", only)
		}
		cases = []string{only}
	}
	// Without it compose would try to pull a tag that was never published.
	itDocker(t, "image", "inspect", "-f", "{{.Id}}", itImage)
	if slices.ContainsFunc(cases, func(name string) bool { return strings.HasPrefix(name, updatePrefix) }) {
		itTagVersions(t)
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // each has its own folder, project and ports
			run[name](t)
		})
	}
}

// itSQLite has the two cases that need no database server.
func itSQLite(t *testing.T) {
	t.Run("install", itSQLiteInstall)
	t.Run("resume", itResume)
	t.Run("same name", itSameName)
	t.Run("quoted name", itQuotedName)
}

// ---- the cases ----

func itSQLiteInstall(t *testing.T) {
	dir := itFolder(t, "sqlite")
	data, books := itTempDir(t, "data"), itTempDir(t, "import")
	itCopy(t, itSample, filepath.Join(books, "sample.cbz"))
	a := itAnswers(t, dir, database{Driver: driverSQLite})
	a.DataDir, a.ImportDir, a.ScanInterval, a.Proxy = data, books, noScan, true

	out := itMustInstall(t, &itQuestions{t: t, dir: dir, onSettings: itUse(a)})

	token := itCheckServer(t, a)
	itCheckEnvMode(t, dir)
	itCheckProxy(t, dir)
	itCheckLoopbackOnly(t, dir, a.Port)
	itCheckImport(t, a.Port, token)
	itCheckOwner(t, data)
	itCheckSecrets(t, out, itPassword, itEnv(t, dir, "SETUP_TOKEN"))
	itCheckAgain(t, a)
	itCheckPlainCompose(t, dir)
	itCheckAfterDown(t, a)
}

// itResume leaves after the containers run and before there is an account.
func itResume(t *testing.T) {
	dir := itFolder(t, "resume")
	a := itAnswers(t, dir, database{Driver: driverSQLite})
	bad := a
	bad.Account.Password = "weak" // the server refuses it, so the account is asked
	first := &itQuestions{
		t: t, dir: dir, onSettings: itUse(bad),
		onAccount: func(*answers, string) error { return ErrCancelled },
	}
	out, err := itInstall(t, first)
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("first run = %v, want ErrCancelled\n%s", err, out)
	}
	if !strings.Contains(err.Error(), dir) {
		t.Errorf("the error does not say how to go on: %v", err)
	}
	if needed, err := newClient(a.Port).needsSetup(t.Context()); err != nil || !needed {
		t.Fatalf("needsSetup = %v, %v, want true", needed, err)
	}

	second := &itQuestions{
		t: t, dir: dir,
		onAccount: func(into *answers, _ string) error { into.Account = a.Account; return nil },
		onStorage: func(*answers, string) error { return nil },
	}
	itMustInstall(t, second)
	second.wantCalls("folder", "account", "storage")
	itCheckServer(t, a)
}

// itSameName continues a folder whose project is run by another one of the same name,
// as after an installation that could not download the image.
func itSameName(t *testing.T) {
	dir := itFolder(t, "twin")
	running := itAnswers(t, dir, database{Driver: driverSQLite})
	stopped := running
	stopped.Dir = filepath.Join(t.TempDir(), filepath.Base(dir))
	stopped.Port = itPort(t, "127.0.0.1")
	// What the first installation left: the files, and no container.
	g := generated{Version: itVersion, SetupToken: rand.Text()}
	if err := writeFiles(os.DirFS("../.."), stopped, g); err != nil {
		t.Fatal(err)
	}
	itMustInstall(t, &itQuestions{t: t, dir: dir, onSettings: itUse(running)})
	before := itSnapshot(t, dir)

	out, err := itInstall(t, &itQuestions{t: t, dir: stopped.Dir})
	if err == nil || !strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "--volumes") {
		t.Errorf("run on the other folder = %v, want an error that names %s\n%s", err, dir, out)
	}
	if after := itSnapshot(t, dir); after != before {
		t.Error("the running installation changed")
	}
	itCheckServer(t, running)
}

// itQuotedName continues an installation whose project somebody wrote with quotes, as the
// token and the port: compose reads them so, and so must the installer. Another folder
// that names the same project is refused.
func itQuotedName(t *testing.T) {
	dir := itFolder(t, "quoted")
	a := itAnswers(t, dir, database{Driver: driverSQLite})
	bad := a
	bad.Account.Password = "weak" // the server refuses it, so the account is asked
	_, err := itInstall(t, &itQuestions{
		t: t, dir: dir, onSettings: itUse(bad),
		onAccount: func(*answers, string) error { return ErrCancelled },
	})
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("first run = %v, want ErrCancelled", err)
	}
	env := itRead(t, filepath.Join(dir, envFile))
	token := itEnv(t, dir, "SETUP_TOKEN")
	for line, byHand := range map[string]string{
		"COMPOSE_PROJECT_NAME=" + projectName(dir): `COMPOSE_PROJECT_NAME="` + projectName(dir) + `"`,
		"SETUP_TOKEN=" + token:                     "SETUP_TOKEN='" + token + "' # mine",
		"MUSEION_PORT=" + a.Port:                   "export MUSEION_PORT=" + a.Port,
	} {
		if !strings.Contains(env, line+"\n") {
			t.Fatalf(".env has no line %s", strings.SplitN(line, "=", 2)[0])
		}
		env = strings.Replace(env, line+"\n", byHand+"\n", 1)
	}
	if err := os.WriteFile(filepath.Join(dir, envFile), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}

	other := filepath.Join(itTempDir(t, "quoted"), "other")
	stopped := itAnswers(t, other, database{Driver: driverSQLite})
	if err := writeFiles(os.DirFS("../.."), stopped, generated{Version: itVersion, SetupToken: rand.Text()}); err != nil {
		t.Fatal(err)
	}
	if err := setEnv(other, map[string]string{"COMPOSE_PROJECT_NAME": projectName(dir)}); err != nil {
		t.Fatal(err)
	}
	before := itServerID(t, dir)
	out, err := itInstall(t, &itQuestions{t: t, dir: other})
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("run on the other folder = %v, want an error that names %s\n%s", err, dir, out)
	}
	if after := itServerID(t, dir); after != before {
		t.Error("the running server was made again")
	}

	second := &itQuestions{
		t: t, dir: dir,
		onAccount: func(into *answers, _ string) error { into.Account = a.Account; return nil },
		onStorage: func(*answers, string) error { return nil },
	}
	itMustInstall(t, second)
	second.wantCalls("folder", "account", "storage")
	itCheckServer(t, a)
}

// itCheckAfterDown: a continued run after `docker compose down` brings back the server
// with its data, and trusts the gateway of the new network.
func itCheckAfterDown(t *testing.T, a answers) {
	t.Helper()
	itCompose(t, a.Dir, "down")
	// As if the network had got another gateway.
	const old = "10.255.255.1/32"
	if err := setEnv(a.Dir, map[string]string{"TRUSTED_PROXIES": old, proxyKey: old}); err != nil {
		t.Fatal(err)
	}
	q := &itQuestions{t: t, dir: a.Dir}
	itMustInstall(t, q)
	q.wantCalls("folder")
	itCheckProxy(t, a.Dir)
	token := itCheckServer(t, a)
	var books struct{ Total int }
	itGet(t, a.Port, "/library/books", token, &books)
	if books.Total != 1 {
		t.Errorf("the library has %d books after down, want 1", books.Total)
	}
}

// itContainerDB is a database in a container of its own, with a Docker volume.
func itContainerDB(t *testing.T, driver string) {
	dir := itFolder(t, driver)
	a := itAnswers(t, dir, database{Driver: driver})

	out := itMustInstall(t, &itQuestions{t: t, dir: dir, onSettings: itUse(a)})

	itCheckServer(t, a)
	itCheckEnvMode(t, dir)
	project := projectName(dir)
	volumes := itDocker(t, "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+project)
	for _, want := range []string{project + "_data", project + "_db"} {
		if !slices.Contains(strings.Fields(volumes), want) {
			t.Errorf("no volume %s among %q", want, volumes)
		}
	}
	itCheckSecrets(t, out, itPassword, itEnv(t, dir, "SETUP_TOKEN"), itEnv(t, dir, "DB_PASSWORD"))
}

func itExistingPostgres(t *testing.T) {
	gateway := itGateway(t)
	// Quotes, $, #, backslashes (also last) and spaces.
	password := `p4ss "double" 'single' $HOME ${X} $$ # not\a comment \" end\`
	port := itStartPostgres(t, gateway, password)
	dir := itFolder(t, "extpg")
	right := database{
		Driver: driverPostgres, External: true,
		Host: "localhost", Port: port, Name: "museion", User: "museion", Password: password,
	}
	wrong := right
	wrong.Password = `wrong-"pass"-$word\`
	a := itAnswers(t, dir, wrong)

	q := &itQuestions{
		t: t, dir: dir, onSettings: itUse(a),
		onDatabase: func(into *answers, problem string) error {
			if problem == "" {
				t.Error("the database is asked again without saying why")
			}
			// What did not start is gone before the question.
			if ids := itProjectContainers(t, projectName(dir)); ids != "" {
				t.Errorf("containers left before the second question: %s", ids)
			}
			into.DB = right
			return nil
		},
	}
	out := itMustInstall(t, q)
	q.wantCalls("folder", "settings", "database")

	a.DB = right
	itCheckServer(t, a)
	itCheckEnvMode(t, dir)
	got := itContainerEnv(t, dir, "DB_PASSWORD")
	if got != password {
		t.Error("the server container does not have the password as typed")
	}
	itCheckSecrets(t, out, itPassword, password, wrong.Password, itEnv(t, dir, "SETUP_TOKEN"))
	itCheckSecrets(t, itRead(t, filepath.Join(dir, overrideFile)), password, wrong.Password)
}

// itRustFSInCompose is the RustFS that the installer starts, with a Docker volume. On
// the way, the database fails, and the storage is refused and changed and changed back.
func itRustFSInCompose(t *testing.T) {
	dir := itFolder(t, "rustfs")
	a := itAnswers(t, dir, database{
		Driver: driverPostgres, External: true,
		Host: "localhost", Port: "1", Name: "museion", User: "museion", Password: "not-there-at-all",
	})
	rustfs := itRustFS(t, "")
	a.S3 = rustfs
	a.S3.Bucket = "no-such-bucket"
	// Nothing listens there.
	elsewhere := s3{
		Kind: storageOther, Bucket: "books", Endpoint: "http://localhost:1", PathStyle: true,
		AccessKey: "nobody", SecretKey: "nothing-" + rand.Text(),
	}

	q := &itQuestions{
		t: t, dir: dir, onSettings: itUse(a),
		onDatabase: func(into *answers, _ string) error {
			// The volume of RustFS is gone with the rest.
			if left := itProjectVolumes(t, projectName(dir)); left != "" {
				t.Errorf("volumes left before the second question: %s", left)
			}
			into.DB = database{Driver: driverSQLite}
			return nil
		},
		onStorage: func(into *answers, problem string) error {
			if into.S3.Kind == storageRustFS {
				into.S3 = elsewhere
				return nil
			}
			if !strings.Contains(problem, elsewhere.Endpoint) || strings.Contains(problem, hostAlias) {
				t.Errorf("the problem does not name the endpoint as typed: %s", problem)
			}
			services := itDocker(t, "ps", "-a", "--format", `{{.Label "com.docker.compose.service"}}`, "--filter",
				"label=com.docker.compose.project="+projectName(dir))
			if strings.Contains(services, "rustfs") || strings.Contains(services, "bucket") {
				t.Errorf("RustFS still runs: %s", services)
			}
			into.S3 = rustfs
			return nil
		},
	}
	out := itMustInstall(t, q)
	q.wantCalls("folder", "settings", "database", "storage", "storage")

	token := itCheckServer(t, a)
	itCheckEnvMode(t, dir)
	itUpload(t, a.Port, token)
	itCheckObjectsOfRustFS(t, dir)
	itCheckKeysStayInside(t, dir, out, rustfs, elsewhere)
	// Again after `down`: the bucket is made once more, which changes nothing.
	itCompose(t, dir, "down")
	itMustInstall(t, &itQuestions{t: t, dir: dir})
	itCheckBook(t, a.Port, itCheckServer(t, a))
}

// itRustFSInFolder keeps the data in folders, and is left before there is an account:
// the second run offers the same RustFS.
func itRustFSInFolder(t *testing.T) {
	dir := itFolder(t, "rustdir")
	data := itTempDir(t, "data")
	a := itAnswers(t, dir, database{Driver: driverSQLite})
	a.DataDir = data
	a.S3 = itRustFS(t, rustfsFolder(data))
	bad := a
	bad.Account.Password = "weak"
	out, err := itInstall(t, &itQuestions{
		t: t, dir: dir, onSettings: itUse(bad),
		onAccount: func(*answers, string) error { return ErrCancelled },
	})
	if !errors.Is(err, ErrCancelled) {
		t.Fatalf("first run = %v, want ErrCancelled\n%s", err, out)
	}

	q := &itQuestions{
		t: t, dir: dir,
		onAccount: func(into *answers, _ string) error { into.Account = a.Account; return nil },
		onStorage: func(into *answers, _ string) error {
			if into.S3.Kind != storageRustFS || into.S3.SecretKey != a.S3.SecretKey {
				t.Errorf("offered %q, not the RustFS of the installation", into.S3.Kind)
			}
			return nil
		},
	}
	out = itMustInstall(t, q)
	q.wantCalls("folder", "account", "storage")

	token := itCheckServer(t, a)
	itUpload(t, a.Port, token)
	itCheckObjectsOfRustFS(t, dir)
	itCheckKeysStayInside(t, dir, out, a.S3)
	// The books are not here, but the database is.
	itCheckFilesOwner(t, data)
	itCheckFilesOwner(t, rustfsFolder(data))
	if _, err := os.Stat(filepath.Join(rustfsFolder(data), a.S3.Bucket)); err != nil {
		t.Errorf("the bucket is not in the folder of RustFS: %v", err)
	}
	if left := itProjectVolumes(t, projectName(dir)); left != "" {
		t.Errorf("volumes made besides the folders: %s", left)
	}
}

// itExistingRustFS is a RustFS that is already there, on this machine, first with a
// wrong key.
func itExistingRustFS(t *testing.T) {
	gateway := itGateway(t)
	address := itStartRustFS(t, gateway)
	store := itBucket(t, "http://"+address, "books")
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	dir := itFolder(t, "ownfs")
	a := itAnswers(t, dir, database{Driver: driverSQLite})
	right := s3{
		Kind: storageOwnRustFS, Bucket: "books", Endpoint: "http://localhost:" + port, Prefix: "museion",
		PathStyle: true, AccessKey: itRustKey, SecretKey: itRustSecret,
	}
	a.S3 = right
	a.S3.SecretKey = "wrong-" + rand.Text()

	q := &itQuestions{
		t: t, dir: dir, onSettings: itUse(a),
		onStorage: func(into *answers, problem string) error {
			if problem == "" {
				t.Error("the storage is asked again without saying why")
			}
			into.S3 = right
			return nil
		},
	}
	out := itMustInstall(t, q)
	q.wantCalls("folder", "settings", "storage")

	token := itCheckServer(t, a)
	itCheckEnvMode(t, dir)
	itUpload(t, a.Port, token)
	itCheckObject(t, store, "books", "museion/")
	itCheckSecrets(t, out, itPassword, right.SecretKey, a.S3.SecretKey, itEnv(t, dir, "SETUP_TOKEN"))
}

// itRustFS is what the storage question gives for the RustFS that the installer starts.
func itRustFS(t *testing.T, folder string) s3 {
	t.Helper()
	s := newS3(storageRustFS)
	s.AccessKey, s.SecretKey, s.Folder = rand.Text(), rand.Text(), folder
	return s
}

// itCheckObjectsOfRustFS: the uploaded book is in the bucket of the RustFS in compose,
// which publishes no port.
func itCheckObjectsOfRustFS(t *testing.T, dir string) {
	t.Helper()
	found := itCompose(t, dir, "exec", "-T", "rustfs", "find", "/data/"+rustfsBucket, "-name", "xl.meta")
	if !strings.Contains(found, "/data/"+rustfsBucket+"/") {
		t.Errorf("the bucket has no object: %q", found)
	}
}

// itCheckKeysStayInside: no key is in the output, in a log or in an argument of a
// process of a container.
func itCheckKeysStayInside(t *testing.T, dir, out string, storages ...s3) {
	t.Helper()
	logs := itCompose(t, dir, "logs", "--no-color")
	args := itDocker(t, append([]string{"inspect", "-f", "{{json .Args}} {{json .Config.Cmd}}"},
		strings.Fields(itProjectContainers(t, projectName(dir)))...)...)
	for _, s := range storages {
		itCheckSecrets(t, out+logs+args, s.SecretKey, itPassword)
	}
}

func itCheckBook(t *testing.T, port, token string) {
	t.Helper()
	var books struct {
		Total int
		Items []struct{ ID int }
	}
	itGet(t, port, "/library/books", token, &books)
	if books.Total != 1 || len(books.Items) != 1 {
		t.Fatalf("the library has %d books, want 1", books.Total)
	}
	var file []byte
	itGet(t, port, "/library/books/"+strconv.Itoa(books.Items[0].ID)+"/file", token, &file)
	if string(file) != itRead(t, itSample) {
		t.Errorf("the book has %d bytes that are not those of the sample", len(file))
	}
}

// itCheckFilesOwner: the files in the folder belong to the user who installed.
func itCheckFilesOwner(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		var info fs.FileInfo
		if err == nil {
			info, err = d.Info()
		}
		if errors.Is(err, fs.ErrNotExist) && path != dir {
			return nil // RustFS makes and removes temporary files
		}
		if err != nil {
			return err
		}
		if uid, _, ok := owner(info); !ok || uid != os.Getuid() {
			t.Errorf("%s is not owned by user %d", path, os.Getuid())
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
}

func itProjectVolumes(t *testing.T, project string) string {
	t.Helper()
	return strings.TrimSpace(itDocker(t, "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+project))
}

// ---- the questions ----

// itQuestions gives prepared answers. A question without one fails the test.
type itQuestions struct {
	t          *testing.T
	dir        string
	version    string // to install, or "" for itVersion
	calls      []string
	onSettings func(*answers, string) error
	onDatabase func(*answers, string) error
	onAccount  func(*answers, string) error
	onStorage  func(*answers, string) error
}

func (q *itQuestions) answer(name string, f func(*answers, string) error, a *answers, problem string) error {
	q.calls = append(q.calls, name)
	// A question asked over and over would never end.
	if f == nil || len(q.calls) > 6 {
		q.t.Errorf("unexpected question %q (%q) after %v", name, problem, q.calls)
		return fmt.Errorf("unexpected question %s: %s", name, problem)
	}
	return f(a, problem)
}

func (q *itQuestions) folder(_ context.Context, a *answers, problem string) error {
	if problem != "" {
		return errors.New(problem)
	}
	a.Dir = q.dir
	q.calls = append(q.calls, "folder")
	return nil
}

func (q *itQuestions) settings(_ context.Context, a *answers) error {
	return q.answer("settings", q.onSettings, a, "")
}

func (q *itQuestions) database(_ context.Context, a *answers, problem string) error {
	return q.answer("database", q.onDatabase, a, problem)
}

func (q *itQuestions) account(_ context.Context, a *answers, problem string) error {
	return q.answer("account", q.onAccount, a, problem)
}

func (q *itQuestions) storage(_ context.Context, a *answers, problem string) error {
	return q.answer("storage", q.onStorage, a, problem)
}

func (q *itQuestions) wantCalls(want ...string) {
	q.t.Helper()
	if !slices.Equal(q.calls, want) {
		q.t.Errorf("questions = %v, want %v", q.calls, want)
	}
}

// The files of the tests are ones that compose reads, so this is not asked.
func (q *itQuestions) confirmShowConfig(context.Context, string) (bool, error) {
	q.t.Error("asked whether to show why compose cannot read the files")
	return false, nil
}

// itUse answers all the settings with those of a.
func itUse(a answers) func(*answers, string) error {
	return func(into *answers, _ string) error { *into = a; return nil }
}

func itAnswers(t *testing.T, dir string, db database) answers {
	return answers{
		Dir: dir, DB: db, ScanInterval: noScan, Port: itPort(t, "127.0.0.1"),
		Account: account{Username: "owner", Email: "owner@example.com", Password: itPassword},
	}
}

// itInstall runs the installer once, and returns what it printed.
func itInstall(t *testing.T, q *itQuestions) (string, error) {
	var out bytes.Buffer
	in := &installer{
		opts:      Options{Version: cmp.Or(q.version, itVersion), Compose: os.DirFS("../.."), Out: &out},
		ask:       q,
		runner:    &terminalRunner{out: &out},
		out:       newPrinter(&out),
		newClient: newClient,
		uid:       os.Geteuid(),
		gid:       os.Getegid(),
		portFree:  checkPort,
	}
	err := in.run(t.Context())
	return out.String(), err
}

func itMustInstall(t *testing.T, q *itQuestions) string {
	t.Helper()
	out, err := itInstall(t, q)
	if err != nil {
		t.Fatalf("the installer failed: %v\n%s", err, out)
	}
	itCheckVolumeNames(t, projectName(q.dir))
	return out
}

// itCheckVolumeNames fails if a container of the project has a volume without a name: one
// that an image declares and the compose files do not. Each new container leaves another.
func itCheckVolumeNames(t *testing.T, project string) {
	t.Helper()
	for id := range strings.FieldsSeq(itProjectContainers(t, project)) {
		format := `{{range .Mounts}}{{if eq .Type "volume"}}{{println $.Name .Destination .Name}}{{end}}{{end}}`
		for line := range strings.Lines(itDocker(t, "inspect", "-f", format, id)) {
			if f := strings.Fields(line); len(f) == 3 && !strings.HasPrefix(f[2], project+"_") {
				t.Errorf("container %s has an unnamed volume on %s", f[0], f[1])
			}
		}
	}
}

// ---- the checks ----

// itCheckServer checks the database and logs in with the account.
func itCheckServer(t *testing.T, a answers) (token string) {
	t.Helper()
	itGet(t, a.Port, "/health/db", "", nil)
	token, err := newClient(a.Port).login(t.Context(), a.Account)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	return token
}

func itCheckEnvMode(t *testing.T, dir string) {
	t.Helper()
	info, err := os.Stat(filepath.Join(dir, envFile))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf(".env has mode %o, want 600", mode)
	}
}

func itCheckProxy(t *testing.T, dir string) {
	t.Helper()
	id := itServerID(t, dir)
	gateway := strings.TrimSpace(itDocker(t, "inspect", "-f",
		"{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}", id))
	if got := itContainerEnv(t, dir, "TRUSTED_PROXIES"); got != gateway+"/32" {
		t.Errorf("TRUSTED_PROXIES = %q, want %q", got, gateway+"/32")
	}
}

func itCheckLoopbackOnly(t *testing.T, dir, port string) {
	t.Helper()
	got := itDocker(t, "inspect", "-f",
		`{{range $p, $b := .NetworkSettings.Ports}}{{range $b}}{{.HostIp}}:{{.HostPort}} {{end}}{{end}}`,
		itServerID(t, dir))
	if want := "127.0.0.1:" + port; strings.TrimSpace(got) != want {
		t.Errorf("published ports = %q, want only %q", got, want)
	}
}

// itCheckImport scans the folder to import and looks for the book.
func itCheckImport(t *testing.T, port, token string) {
	t.Helper()
	var scan struct{ Added, Skipped, Failed int }
	itCall(t, http.MethodPost, port, "/library/scan", token, "", nil, http.StatusOK, &scan)
	if scan.Added+scan.Skipped != 1 || scan.Failed != 0 {
		t.Errorf("scan = %+v, want the one sample book", scan)
	}
	var books struct{ Total int }
	itGet(t, port, "/library/books", token, &books)
	if books.Total != 1 {
		t.Errorf("the library has %d books, want 1", books.Total)
	}
}

// itCheckOwner: the files the server made belong to the user who installed.
func itCheckOwner(t *testing.T, data string) {
	t.Helper()
	files := 0
	err := filepath.WalkDir(data, func(path string, d fs.DirEntry, err error) error {
		var info fs.FileInfo
		if err == nil {
			info, err = d.Info()
		}
		// The journal of SQLite comes and goes while the server runs.
		if errors.Is(err, fs.ErrNotExist) && path != data {
			return nil
		}
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != os.Getuid() {
			t.Errorf("%s is not owned by user %d", path, os.Getuid())
		}
		if !d.IsDir() {
			files++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the data folder: %v", err)
	}
	// The database and the book.
	if _, err := os.Stat(filepath.Join(data, "museion.db")); err != nil || files < 2 {
		t.Errorf("the data folder has %d files, database: %v", files, err)
	}
}

// itCheckAgain runs the installer on the same folder: it must ask only for it and
// change nothing.
func itCheckAgain(t *testing.T, a answers) {
	t.Helper()
	before := itSnapshot(t, a.Dir)
	q := &itQuestions{t: t, dir: a.Dir}
	out := itMustInstall(t, q)
	q.wantCalls("folder")
	if !strings.Contains(out, "Found an installation") {
		t.Errorf("the second run did not find the installation:\n%s", out)
	}
	if after := itSnapshot(t, a.Dir); after != before {
		t.Error("the second run changed the files or the containers")
	}
	itCheckServer(t, a)
}

// itSnapshot is the content of the installation's files and when its server started.
func itSnapshot(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		if !e.IsDir() {
			b.WriteString(e.Name() + "\n" + itRead(t, filepath.Join(dir, e.Name())) + "\n")
		}
	}
	b.WriteString(itDocker(t, "inspect", "-f", "{{.Id}} {{.State.StartedAt}}", itServerID(t, dir)))
	return b.String()
}

// itCheckPlainCompose: COMPOSE_FILE in .env is all that docker compose needs.
func itCheckPlainCompose(t *testing.T, dir string) {
	t.Helper()
	ps := itCompose(t, dir, "ps", "--services")
	if !slices.Contains(strings.Fields(ps), "server") {
		t.Errorf("docker compose ps in the folder shows %q, want the server", ps)
	}
	if config := itCompose(t, dir, "config"); !strings.Contains(config, "target: /library") {
		t.Error("docker compose in the folder does not read compose.override.yaml")
	}
}

func itCheckSecrets(t *testing.T, text string, secrets ...string) {
	t.Helper()
	for i, secret := range secrets {
		if secret == "" {
			t.Errorf("secret %d is empty, so nothing was checked", i)
		} else if strings.Contains(text, secret) {
			t.Errorf("secret %d is in the output", i)
		}
	}
}

// ---- the API ----

func itCall(t *testing.T, method, port, path, token, contentType string, body io.Reader, want int, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:"+port+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != want {
		t.Fatalf("%s %s = %d %s %v, want %d", method, path, res.StatusCode, answer, err, want)
	}
	if out == nil {
		return
	}
	if raw, ok := out.(*[]byte); ok { // for an answer that is no JSON
		*raw = answer
		return
	}
	if err := json.Unmarshal(answer, out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
}

func itGet(t *testing.T, port, path, token string, out any) {
	t.Helper()
	itCall(t, http.MethodGet, port, path, token, "", nil, http.StatusOK, out)
}

func itUpload(t *testing.T, port, token string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "sample.cbz")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, itRead(t, itSample)); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	itCall(t, http.MethodPost, port, "/library/books/upload", token, form.FormDataContentType(),
		&body, http.StatusCreated, nil)
}

// ---- S3 and PostgreSQL of the test ----

func itStartPostgres(t *testing.T, gateway, password string) (port string) {
	t.Helper()
	port = itPort(t, gateway)
	name := itContainer(t, "pg", []string{"POSTGRES_PASSWORD=" + password},
		"-p", gateway+":"+port+":5432", "-e", "POSTGRES_PASSWORD",
		"-e", "POSTGRES_USER=museion", "-e", "POSTGRES_DB=museion", "postgres:18-alpine")
	itPoll(t, "postgres", func(ctx context.Context) error {
		// Over TCP: while it creates the database, it only listens on a socket.
		return exec.CommandContext(ctx, "docker", "exec", name, "pg_isready", "-h", "127.0.0.1", "-U", "museion").Run()
	})
	return port
}

func itStartRustFS(t *testing.T, gateway string) (address string) {
	t.Helper()
	address = net.JoinHostPort(gateway, itPort(t, gateway))
	itContainer(t, "s3", nil, "-p", address+":9000",
		"-e", "RUSTFS_ACCESS_KEY="+itRustKey, "-e", "RUSTFS_SECRET_KEY="+itRustSecret, "rustfs/rustfs:1.1.0")
	return address
}

// itContainer starts a container of the test, removed with its volumes at the end.
func itContainer(t *testing.T, kind string, env []string, args ...string) (name string) {
	t.Helper()
	name = "museion-it-" + kind + "-" + itSuffix()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), time.Minute)
		defer cancel()
		if t.Failed() {
			logs, err := exec.CommandContext(ctx, "docker", "logs", "--tail", "50", name).CombinedOutput()
			t.Logf("logs of %s: %v\n%s", name, err, logs)
		}
		if out, err := exec.CommandContext(ctx, "docker", "rm", "-f", "-v", name).CombinedOutput(); err != nil {
			t.Errorf("remove %s: %v: %s", name, err, out)
		}
	})
	cmd := exec.CommandContext(t.Context(), "docker", append([]string{"run", "-d", "--name", name}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("start %s: %v: %s", name, err, out)
	}
	return name
}

// itBucket makes the bucket, once the server answers.
func itBucket(t *testing.T, endpoint, bucket string) *awss3.Client {
	t.Helper()
	client := awss3.New(awss3.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(endpoint),
		UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: itRustKey, SecretAccessKey: itRustSecret}, nil
		}),
	})
	itPoll(t, "the S3 server", func(ctx context.Context) error {
		_, err := client.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String(bucket)})
		return err
	})
	return client
}

// itCheckObject: the uploaded book is in the bucket.
func itCheckObject(t *testing.T, client *awss3.Client, bucket, prefix string) {
	t.Helper()
	info, err := os.Stat(itSample)
	if err != nil {
		t.Fatal(err)
	}
	list, err := client.ListObjectsV2(t.Context(), &awss3.ListObjectsV2Input{
		Bucket: aws.String(bucket), Prefix: aws.String(prefix),
	})
	if err != nil {
		t.Fatalf("list the bucket: %v", err)
	}
	for _, o := range list.Contents {
		if aws.ToInt64(o.Size) == info.Size() {
			return
		}
	}
	t.Errorf("the book is not among the %d objects under %s", len(list.Contents), prefix)
}

// ---- folders, ports and docker ----

// itFolder is a new installation folder, whose project is removed at the end.
func itFolder(t *testing.T, kind string) string {
	t.Helper()
	dir := itTempDir(t, "museion-it-"+kind+"-"+itSuffix())
	project := projectName(dir)
	// Registered after TempDir, so it runs while the folder is still there.
	t.Cleanup(func() { itRemoveProject(t, dir, project) })
	return dir
}

// itTempDir is a folder that does not exist yet.
func itTempDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if name == "import" || name == "data" {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func itSuffix() string { return strings.ToLower(rand.Text()[:8]) }

func itRemoveProject(t *testing.T, dir, project string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 3*time.Minute)
	defer cancel()
	_, err := os.Stat(filepath.Join(dir, envFile))
	if err == nil {
		if t.Failed() {
			out, err := itCleanCompose(ctx, dir, "logs", "--no-color", "--tail", "60")
			t.Logf("compose logs of %s: %v\n%s", project, err, out)
		}
		if out, err := itCleanCompose(ctx, dir, "down", "--volumes", "--remove-orphans"); err != nil {
			t.Errorf("compose down in %s: %v: %s", dir, err, out)
		}
	}
	// Whatever is left of this project only: its name is unique to this run.
	filter := "label=com.docker.compose.project=" + project
	for _, kind := range [][]string{{"ps", "-aq"}, {"volume", "ls", "-q"}, {"network", "ls", "-q"}} {
		out, err := exec.CommandContext(ctx, "docker", append(kind, "--filter", filter)...).CombinedOutput()
		if err != nil || len(bytes.TrimSpace(out)) != 0 {
			t.Errorf("left of project %s after down: docker %v: %s %v", project, kind, out, err)
		}
	}
}

// itCleanCompose runs docker compose as a user would.
func itCleanCompose(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := itComposeCommand(ctx, dir, args...).CombinedOutput()
	return string(out), err
}

// itComposeCommand is docker compose without the variables of this process.
func itComposeCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"compose"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PWD=" + dir}
	for _, name := range []string{"PATH", "HOME", "DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CONTEXT", "XDG_RUNTIME_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd
}

func itCompose(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := itCleanCompose(t.Context(), dir, args...)
	if err != nil {
		t.Fatalf("docker compose %v: %v: %s", args, err, out)
	}
	return out
}

func itDocker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("%w: %s", err, exit.Stderr)
		}
		t.Fatalf("docker %v: %v", args, err)
	}
	return string(out)
}

func itProjectContainers(t *testing.T, project string) string {
	t.Helper()
	return strings.TrimSpace(itDocker(t, "ps", "-aq", "--filter", "label=com.docker.compose.project="+project))
}

func itServerID(t *testing.T, dir string) string {
	t.Helper()
	id := strings.TrimSpace(itDocker(t, "ps", "-q",
		"--filter", "label=com.docker.compose.project="+projectName(dir),
		"--filter", "label=com.docker.compose.service=server"))
	if id == "" {
		t.Fatal("the server container is not running")
	}
	return id
}

func itContainerEnv(t *testing.T, dir, key string) string {
	t.Helper()
	var env []string
	out := itDocker(t, "inspect", "-f", "{{json .Config.Env}}", itServerID(t, dir))
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, key+"="); ok {
			return value
		}
	}
	return ""
}

// itGateway is the address of this machine that host.docker.internal stands for.
func itGateway(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(itDocker(t, "network", "inspect", "bridge", "-f", "{{(index .IPAM.Config 0).Gateway}}"))
}

func itPort(t *testing.T, host string) string {
	t.Helper()
	var config net.ListenConfig
	l, err := config.Listen(t.Context(), "tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatalf("no free port on %s: %v", host, err)
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("not a TCP address: %v", l.Addr())
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return strconv.Itoa(addr.Port)
}

// itPoll tries until ready succeeds, for itReady at most.
func itPoll(t *testing.T, what string, ready func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), itReady)
	defer cancel()
	for {
		err := ready(ctx)
		if err == nil {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("%s is not ready: %v", what, err)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// ---- files ----

func itEnv(t *testing.T, dir, key string) string {
	t.Helper()
	value, err := readEnv(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func itRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) // #nosec G304 -- a file of the test
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func itCopy(t *testing.T, from, to string) {
	t.Helper()
	if err := os.WriteFile(to, []byte(itRead(t, from)), 0o600); err != nil {
		t.Fatal(err)
	}
}
