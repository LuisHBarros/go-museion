package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// testCompose stands for the compose files of the repository, which are only copied.
var testCompose = fstest.MapFS{
	composeFile:  {Data: []byte("base\n")},
	postgresFile: {Data: []byte("postgres\n")},
	mysqlFile:    {Data: []byte("mysql\n")},
	rustfsFile:   {Data: []byte("rustfs\n")},
}

// These are what Docker Compose 5.8.1 gives back as the value on the left, tried with
// `docker compose config`.
var envLines = []struct{ value, line string }{
	{"", `K=`},
	{"Aa0_./:,@%+=-", `K=Aa0_./:,@%+=-`},
	{"a b", `K="a b"`},
	{" lead ", `K=" lead "`},
	{`say "hi"`, `K="say \"hi\""`},
	{"it's", `K="it's"`},
	{"a$b${X}$$", `K="a\$b\${X}\$\$"`},
	{"#a #b", `K="#a #b"`},
	{`a\b\n`, `K="a\\b\\n"`},
	{`end\`, `K="end\\"`},
	{`\'`, `K="\\'"`},
	{`a\$`, `K="a\\\$"`},
	{"ção 日本", `K="ção 日本"`},
}

func TestEnvLine(t *testing.T) {
	for _, tt := range envLines {
		if got := envLine("K", tt.value); got != tt.line {
			t.Errorf("envLine(%q) = %s, want %s", tt.value, got, tt.line)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func testAnswers(dir string) answers {
	return answers{Dir: dir, Port: "8000", DB: database{Driver: driverSQLite}}
}

var testGenerated = generated{Version: "v1.2.3", SetupToken: "TOKEN", DBPassword: "DBPASS"}

func TestWriteFilesDefaults(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "museion")
	if err := writeFiles(testCompose, testAnswers(dir), testGenerated); err != nil {
		t.Fatal(err)
	}
	want := envMarker + "\nCOMPOSE_FILE=compose.yaml\nCOMPOSE_PROJECT_NAME=museion\nMUSEION_VERSION=v1.2.3\nMUSEION_PORT=8000\nSETUP_TOKEN=TOKEN\n"
	if got := readFile(t, filepath.Join(dir, envFile)); got != want {
		t.Errorf(".env = %q, want %q", got, want)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("files = %v, want .env and compose.yaml only", entries)
	}
	info, err := os.Stat(filepath.Join(dir, envFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode of .env = %v", info.Mode())
	}
	if ok, err := installed(dir); !ok || err != nil {
		t.Errorf("installed = %v, %v", ok, err)
	}
}

func TestWriteFilesAll(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "museion")
	a := testAnswers(dir)
	a.DB = database{Driver: driverMySQL}
	a.DataDir = filepath.Join(t.TempDir(), `da ta: "$x"`)
	a.ImportDir, a.ScanInterval = "/srv/books", "6h"
	a.S3 = s3{Kind: storageOther, Region: "eu-west-1", AccessKey: "AK", SecretKey: `se$cret\`}
	g := testGenerated
	g.User = "1000:1000"
	if err := writeFiles(testCompose, a, g); err != nil {
		t.Fatal(err)
	}

	env := readFile(t, filepath.Join(dir, envFile))
	for _, line := range []string{
		"COMPOSE_FILE=compose.yaml:compose.mysql.yaml:compose.override.yaml",
		"DB_PASSWORD=DBPASS", "LIBRARY_PATHS=/library", "SCAN_INTERVAL=6h",
		"AWS_ACCESS_KEY_ID=AK", `AWS_SECRET_ACCESS_KEY="se\$cret\\"`, "AWS_REGION=eu-west-1",
	} {
		if !strings.Contains(env, "\n"+line+"\n") {
			t.Errorf(".env lacks %s:\n%s", line, env)
		}
	}
	data := strings.ReplaceAll(a.DataDir, `"$x"`, `\"$$x\"`)
	mountData := "      - type: bind\n        source: \"" + data + "\"\n        target: /data\n" +
		"        read_only: false\n        bind: {create_host_path: false}\n"
	want := "# Written by museion install, which replaces it. Compose reads $$ as $.\nservices:\n" +
		"  migrate:\n    user: \"1000:1000\"\n    volumes:\n" + mountData +
		"  server:\n    user: \"1000:1000\"\n    volumes:\n" + mountData +
		"      - type: bind\n        source: \"/srv/books\"\n        target: /library\n" +
		"        read_only: true\n        bind: {create_host_path: false}\n"
	if got := readFile(t, filepath.Join(dir, overrideFile)); got != want {
		t.Errorf("override =\n%s\nwant\n%s", got, want)
	}
	if info, err := os.Stat(a.DataDir); err != nil || !info.IsDir() {
		t.Errorf("data folder: %v", err)
	}
}

func TestOverrideExternalDB(t *testing.T) {
	for host, local := range map[string]bool{
		"localhost": true, "LocalHost": true, "127.0.0.1": true, "::1": true, "db.example.org": false,
	} {
		a := testAnswers("/x")
		a.DB = database{Driver: driverPostgres, External: true, Host: host, Port: "5432", Name: "mu$eion", User: `a"b`, Password: "secret"}
		data, err := overrideYAML(a, generated{User: "1:1"})
		if err != nil {
			t.Fatal(err)
		}
		got := string(data)
		wantHost := host
		if local {
			wantHost = hostAlias // compose.yaml lets the containers resolve it
		}
		service := "    environment:\n      DB_DRIVER: \"postgres\"\n      DB_HOST: \"" + wantHost + "\"\n" +
			"      DB_PORT: \"5432\"\n      DB_NAME: \"mu$$eion\"\n      DB_USER: \"a\\\"b\"\n" +
			"      DB_PASSWORD: ${DB_PASSWORD}\n"
		// Without a data folder, the user of the image stays.
		want := "services:\n  migrate:\n" + service + "  server:\n" + service
		if !strings.HasSuffix(got, "$.\n"+want) {
			t.Errorf("%s: override =\n%s\nwant\n%s", host, got, want)
		}
	}
}

func TestOverrideImportOnly(t *testing.T) {
	a := testAnswers("/x")
	a.ImportDir = "/srv/books"
	data, err := overrideYAML(a, generated{})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); strings.Contains(got, "migrate") || !strings.Contains(got, "/srv/books") {
		t.Errorf("override =\n%s", got)
	}
}

func TestWriteFilesAgain(t *testing.T) {
	dir := t.TempDir()
	a := testAnswers(dir)
	a.DB = database{Driver: driverPostgres}
	a.ImportDir = "/srv/books"
	if err := writeFiles(testCompose, a, testGenerated); err != nil {
		t.Fatal(err)
	}
	a.DB = database{Driver: driverMySQL, External: true, Host: "db", Password: "theirs"}
	a.ImportDir = ""
	if err := writeFiles(testCompose, a, testGenerated); err != nil {
		t.Fatal(err)
	}
	env := readFile(t, filepath.Join(dir, envFile))
	if !strings.Contains(env, "COMPOSE_FILE=compose.yaml:compose.override.yaml\n") ||
		!strings.Contains(env, "DB_PASSWORD=theirs\n") || strings.Contains(env, "LIBRARY") {
		t.Errorf(".env =\n%s", env)
	}
	a.DB = database{Driver: driverSQLite}
	if err := writeFiles(testCompose, a, testGenerated); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("files = %v, want .env and compose.yaml only", entries)
	}
}

func TestWriteFilesErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	blocked := t.TempDir()
	if err := os.MkdirAll(filepath.Join(blocked, envFile, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	stale := t.TempDir()
	if err := os.MkdirAll(filepath.Join(stale, mysqlFile, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	badUser := testAnswers(t.TempDir())
	badUser.DataDir = t.TempDir()

	for name, tt := range map[string]struct {
		compose fstest.MapFS
		a       answers
	}{
		"folder is a file":    {testCompose, testAnswers(file)},
		"no compose file":     {fstest.MapFS{}, testAnswers(t.TempDir())},
		".env is a folder":    {testCompose, testAnswers(blocked)},
		"stale file stays":    {testCompose, testAnswers(stale)},
		"bad container user":  {testCompose, badUser},
		"data folder is file": {testCompose, answers{Dir: t.TempDir(), DataDir: file}},
	} {
		if err := writeFiles(tt.compose, tt.a, generated{User: "me"}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestDataOwner(t *testing.T) {
	for _, tt := range []struct {
		user     string
		euid     int
		uid, gid int
		chown    bool
		fails    bool
	}{
		{user: "", euid: 0, uid: imageUID, gid: imageUID, chown: true},
		{user: "", euid: imageUID, uid: imageUID, gid: imageUID},
		{user: "", euid: 1000, fails: true},
		{user: "1000:100", euid: 0, uid: 1000, gid: 100, chown: true},
		{user: "1000:100", euid: 1000, uid: 1000, gid: 100},
		{user: "0:0", euid: 1000},
		{user: "1000", euid: 0, fails: true},
		{user: "a:b", euid: 0, fails: true},
	} {
		uid, gid, chown, err := dataOwner(tt.user, tt.euid, imageUID)
		if (err != nil) != tt.fails || uid != tt.uid || gid != tt.gid || chown != tt.chown {
			t.Errorf("dataOwner(%q, %d) = %d, %d, %v, %v", tt.user, tt.euid, uid, gid, chown, err)
		}
	}
}

func TestSetAndReadEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, envFile)
	content := envMarker + "\n# mine\nMUSEION_PORT=8000\nOTHER=\"a b\"\nMUSEION_PORT=9000\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := readEnv(dir, "MUSEION_PORT"); got != "9000" || err != nil {
		t.Errorf("readEnv = %q, %v", got, err)
	}
	if err := setEnv(dir, map[string]string{"MUSEION_PORT": "8080", "TRUSTED_PROXIES": "172.18.0.1", "A": "$"}); err != nil {
		t.Fatal(err)
	}
	want := envMarker + "\n# mine\nMUSEION_PORT=8080\nOTHER=\"a b\"\nA=\"\\$\"\nTRUSTED_PROXIES=172.18.0.1\n"
	if got := readFile(t, path); got != want {
		t.Errorf(".env = %q, want %q", got, want)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
	if got, err := readEnv(dir, "SETUP_TOKEN"); got != "" || err != nil {
		t.Errorf("readEnv of an absent key = %q, %v", got, err)
	}
}

func TestEnvWithoutFile(t *testing.T) {
	dir := t.TempDir()
	if ok, err := installed(dir); ok || err != nil {
		t.Errorf("installed = %v, %v", ok, err)
	}
	if _, err := readEnv(dir, "A"); err == nil {
		t.Error("readEnv: no error")
	}
	if err := setEnv(dir, nil); err == nil {
		t.Error("setEnv: no error")
	}
	if err := os.WriteFile(filepath.Join(dir, envFile), []byte("A=1\n"+envMarker+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := installed(dir); ok || err != nil {
		t.Errorf("installed with another .env = %v, %v", ok, err)
	}
	other := t.TempDir()
	if err := os.Mkdir(filepath.Join(other, envFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := installed(other); err == nil {
		t.Error("installed with a folder as .env: no error")
	}
}

// A first call that fails must leave a folder that the next run accepts.
func TestWriteFilesRemovesWhatItMade(t *testing.T) {
	noPostgres := fstest.MapFS{composeFile: testCompose[composeFile]}
	for name, existed := range map[string]bool{"new folder": false, "empty folder": true} {
		dir := filepath.Join(t.TempDir(), "museion")
		if existed {
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		a := testAnswers(dir)
		a.DB = database{Driver: driverPostgres}
		a.DataDir = filepath.Join(dir, "my", "data")
		g := generated{User: strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())}
		if err := writeFiles(noPostgres, a, g); err == nil {
			t.Fatalf("%s: no error", name)
		}
		left, err := os.ReadDir(dir)
		if existed && (err != nil || len(left) != 0) || !existed && !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: left %v, %v", name, left, err)
		}
	}
}

func TestWriteFilesKeepsWhatWasThere(t *testing.T) {
	dir := t.TempDir()
	a := testAnswers(dir)
	if err := writeFiles(testCompose, a, testGenerated); err != nil {
		t.Fatal(err)
	}
	a.DB = database{Driver: driverPostgres}
	if err := writeFiles(fstest.MapFS{composeFile: testCompose[composeFile]}, a, testGenerated); err == nil {
		t.Fatal("no error")
	}
	for _, name := range []string{composeFile, envFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
}

func rustfsAnswer(folder string) s3 {
	s := newS3(storageRustFS)
	s.AccessKey, s.SecretKey, s.Folder = "AK", "SK", folder
	return s
}

func TestWriteFilesRustFS(t *testing.T) {
	base := t.TempDir()
	a := testAnswers(filepath.Join(base, "museion"))
	a.DataDir = filepath.Join(base, "data")
	a.S3 = rustfsAnswer(rustfsFolder(a.DataDir))
	g := testGenerated
	g.User = strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	if err := writeFiles(testCompose, a, g); err != nil {
		t.Fatal(err)
	}
	env := readFile(t, filepath.Join(a.Dir, envFile))
	for _, line := range []string{
		"COMPOSE_FILE=compose.yaml:compose.rustfs.yaml:compose.override.yaml",
		"MUSEION_RUSTFS_DATA=" + a.DataDir + "-rustfs", "MUSEION_RUSTFS_USER=" + g.User,
		"AWS_ACCESS_KEY_ID=AK", "AWS_SECRET_ACCESS_KEY=SK", "MUSEION_S3=pending",
	} {
		if !strings.Contains(env, "\n"+line+"\n") {
			t.Errorf(".env lacks %s:\n%s", line, env)
		}
	}
	if strings.Contains(env, "AWS_REGION") {
		t.Errorf(".env has a region:\n%s", env)
	}
	if info, err := os.Stat(a.S3.Folder); err != nil || !info.IsDir() {
		t.Errorf("folder of RustFS: %v", err)
	}
	if got := readFile(t, filepath.Join(a.Dir, rustfsFile)); got != "rustfs\n" {
		t.Errorf("%s = %q", rustfsFile, got)
	}
	// Another answer takes the file away.
	a.S3 = s3{}
	if err := writeFiles(testCompose, a, g); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.Dir, rustfsFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is left: %v", rustfsFile, err)
	}
}

func TestApplyStorage(t *testing.T) {
	dir := t.TempDir()
	a := testAnswers(dir)
	a.DB = database{Driver: driverPostgres}
	a.ImportDir = "/srv/books"
	if err := writeFiles(testCompose, a, testGenerated); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(t.TempDir(), "data-rustfs")
	const without = "compose.yaml:compose.postgres.yaml:compose.override.yaml"
	const with = "compose.yaml:compose.postgres.yaml:compose.rustfs.yaml:compose.override.yaml"
	own := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	for _, step := range []struct {
		name  string
		s3    s3
		files string
		env   map[string]string
	}{
		{"RustFS in a folder", rustfsAnswer(folder), with, map[string]string{
			"AWS_ACCESS_KEY_ID": "AK", rustfsDataKey: folder, rustfsUserKey: own,
		}},
		{"another service", s3{Kind: storageOther, Region: "auto", AccessKey: "B", SecretKey: "C"}, without, map[string]string{
			"AWS_ACCESS_KEY_ID": "B", "AWS_REGION": "auto", rustfsDataKey: folder,
		}},
		// As in a continued installation, which does not know the folder: .env does.
		{"RustFS again", rustfsAnswer(""), with, map[string]string{"AWS_REGION": "", rustfsDataKey: folder}},
		{"no object storage", s3{}, without, map[string]string{"AWS_ACCESS_KEY_ID": "", "AWS_SECRET_ACCESS_KEY": ""}},
	} {
		if err := applyStorage(t.Context(), testCompose, envDocker(dir), step.s3, own); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		step.env["COMPOSE_FILE"] = step.files
		for key, want := range step.env {
			if got, err := readEnv(dir, key); got != want || err != nil {
				t.Errorf("%s: %s=%q, %v; want %q", step.name, key, got, err, want)
			}
		}
		_, err := os.Stat(filepath.Join(dir, rustfsFile))
		if (err == nil) != (step.files == with) {
			t.Errorf("%s: %s: %v", step.name, rustfsFile, err)
		}
	}
}

func TestApplyStorageErrors(t *testing.T) {
	if err := applyStorage(t.Context(), testCompose, envDocker(t.TempDir()), s3{}, ""); err == nil {
		t.Error("without .env: no error")
	}
	dir := t.TempDir()
	if err := writeFiles(testCompose, testAnswers(dir), testGenerated); err != nil {
		t.Fatal(err)
	}
	if err := applyStorage(t.Context(), fstest.MapFS{}, envDocker(dir), rustfsAnswer(""), ""); err == nil {
		t.Error("without compose.rustfs.yaml: no error")
	}
	if err := applyStorage(t.Context(), testCompose, envDocker(dir), rustfsAnswer(filepath.Join(dir, envFile, "x")), "1:1"); err == nil {
		t.Error("with a file in the way of the folder: no error")
	}
}

// envDocker is a docker whose compose reads the files of dir.
func envDocker(dir string) docker {
	return docker{run: &scriptedDocker{files: &fakeCompose{}}, dir: dir}
}

func TestStorageFiles(t *testing.T) {
	dir := t.TempDir()
	if got := storageFiles(dir, "", ":", true); !slices.Equal(got, []string{composeFile, rustfsFile}) {
		t.Errorf("without COMPOSE_FILE: %v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, overrideFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := storageFiles(dir, "", ":", true); !slices.Equal(got, []string{composeFile, rustfsFile, overrideFile}) {
		t.Errorf("with an override: %v", got)
	}
	got := storageFiles(dir, "compose.yaml:compose.rustfs.yaml:mine.yaml", ":", false)
	if !slices.Equal(got, []string{composeFile, "mine.yaml"}) {
		t.Errorf("without RustFS: %v", got)
	}
}

// The compose.yaml of a version before this one lets no container reach this machine.
func TestApplyStorageReplacesAnOldComposeFile(t *testing.T) {
	local := s3{Kind: storageOwnRustFS, Endpoint: "http://localhost:9000"}
	for name, tc := range map[string]struct {
		s    s3
		old  string
		want string
	}{
		"old, on this machine": {local, "old\n", "base\n"},
		"old, elsewhere":       {s3{Kind: storageOther, Endpoint: "https://s3.example.com"}, "old\n", "old\n"},
		"with the name":        {local, "host.docker.internal:host-gateway\n", "host.docker.internal:host-gateway\n"},
	} {
		dir := t.TempDir()
		if err := writeFiles(testCompose, testAnswers(dir), testGenerated); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, composeFile), []byte(tc.old), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := applyStorage(t.Context(), testCompose, envDocker(dir), tc.s, ""); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, filepath.Join(dir, composeFile)); got != tc.want {
			t.Errorf("%s: compose.yaml = %q", name, got)
		}
	}
}

func TestHasEnvLine(t *testing.T) {
	dir := t.TempDir()
	if hasEnvLine(dir, "A", "x y") {
		t.Error("without .env")
	}
	if err := os.WriteFile(filepath.Join(dir, envFile), []byte(envLine("A", "x y")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !hasEnvLine(dir, "A", "x y") || hasEnvLine(dir, "A", "x") || hasEnvLine(dir, "B", "x y") {
		t.Error("wrong answer")
	}
}
