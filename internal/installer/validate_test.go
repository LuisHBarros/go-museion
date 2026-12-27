package installer

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestExpandDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"":         "",
		"  ":       "",
		"~":        home,
		"~/a/../b": filepath.Join(home, "b"),
		" /x//y/ ": "/x/y",
		"rel":      filepath.Join(here, "rel"),
		"~other":   filepath.Join(here, "~other"),
	} {
		if got := expandDir(in); got != want {
			t.Errorf("expandDir(%q) = %q, want %q", in, got, want)
		}
	}
}

// folders makes what the checks of folders look at.
func folders(t *testing.T) (empty, full, file, ours string) {
	t.Helper()
	empty, full, ours = t.TempDir(), t.TempDir(), t.TempDir()
	file = filepath.Join(full, "file")
	for path, content := range map[string]string{file: "", filepath.Join(ours, envFile): envMarker + "\n"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return empty, full, file, ours
}

func TestCheckDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	empty, full, file, ours := folders(t)
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, dir       string
		install, asData bool // accepted
	}{
		{"nothing", "", false, false},
		{"new", filepath.Join(empty, "a", "b"), true, true},
		{"empty", empty, true, true},
		{"full", full, false, false},
		{"installed", ours, true, false},
		{"file", file, false, false},
		{"inside a file", filepath.Join(file, "a"), false, false},
		{"control character", empty + "/a\nb", false, false},
		{"root", "/", false, false},
		{"home", "~", false, true},
		{"link to home", link, false, true},
		{"no usable name", filepath.Join(empty, "___"), false, true},
	} {
		if err := checkDir(tt.dir); (err == nil) != tt.install {
			t.Errorf("checkDir %s: %v", tt.name, err)
		}
		if err := checkDataDir(tt.dir); (err == nil) != tt.asData {
			t.Errorf("checkDataDir %s: %v", tt.name, err)
		}
	}
	if entries, err := os.ReadDir(empty); err != nil || len(entries) != 0 {
		t.Errorf("a check created something: %v, %v", entries, err)
	}
}

func TestCheckDirsWithoutPermission(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may do anything")
	}
	readOnly, closed := t.TempDir(), t.TempDir()
	chmod(t, readOnly, 0o500)
	chmod(t, closed, 0)
	for _, dir := range []string{readOnly, filepath.Join(readOnly, "new"), closed, filepath.Join(closed, "new")} {
		if err := checkDataDir(dir); err == nil {
			t.Errorf("checkDataDir(%s): no error", dir)
		}
	}
	if err := checkImportDir(closed, true); err == nil {
		t.Error("checkImportDir of a closed folder: no error")
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, 0o700); err != nil {
			t.Error(err)
		}
	})
}

func TestCheckImportDir(t *testing.T) {
	_, _, file, _ := folders(t)
	private, public := filepath.Join(t.TempDir(), "it's private"), t.TempDir()
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	chmod(t, public, 0o755)
	for _, tt := range []struct {
		dir            string
		asUser, asUID2 bool // accepted
	}{
		{"", false, false},
		{file, false, false},
		{filepath.Join(public, "no"), false, false},
		{public, true, true},
		{private, true, false},
	} {
		if err := checkImportDir(tt.dir, true); (err == nil) != tt.asUser {
			t.Errorf("checkImportDir(%q, true): %v", tt.dir, err)
		}
		if err := checkImportDir(tt.dir, false); (err == nil) != tt.asUID2 {
			t.Errorf("checkImportDir(%q, false): %v", tt.dir, err)
		}
	}
	err := checkImportDir(private, false)
	if err == nil || !strings.Contains(err.Error(), `chmod -R o+rX '`) || !strings.Contains(err.Error(), `it'\''s private'`) {
		t.Errorf("the error does not say what to do: %v", err)
	}
}

func TestCheckPort(t *testing.T) {
	var config net.ListenConfig
	l, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	_, taken, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "0", "65536", "-1", "+80", "http", taken} {
		if err := checkPort(bad); err == nil {
			t.Errorf("checkPort(%q): no error", bad)
		}
	}
	if err := checkDBPort(taken); err != nil {
		t.Errorf("checkDBPort(%s): %v", taken, err)
	}
	// A port that is closed to this user, or free; 1 is hardly ever taken.
	if err := checkPort(strconv.Itoa(1)); err != nil {
		t.Errorf("checkPort(1): %v", err)
	}
}

func TestCheckText(t *testing.T) {
	long := strings.Repeat("a", maxEndpointLength+1)
	for _, tt := range []struct {
		name  string
		check func(string) error
		good  []string
		bad   []string
	}{
		{"required", required, []string{"a"}, []string{"", "  "}},
		{"plainLine", plainLine, []string{"", `a "b" $c ção`}, []string{"a\nb", "a\tb", "a\x7f", "\xff"}},
		{
			"checkEndpoint", checkEndpoint,
			[]string{
				"", "http://minio:9000", " https://s3.example.org/x ",
				// The server gets these as host.docker.internal.
				"http://localhost:9000", "https://s3.localhost", "http://127.0.0.1", "http://[::1]:9000",
			},
			[]string{
				"minio:9000", "ftp://a", "http://", "http://u:p@host", "http://a b", "http://a/" + long,
			},
		},
		{
			"checkRegion", checkRegion,
			[]string{"", " eu-west-1 ", "auto"},
			[]string{"eu west", "é", "a\nb", long},
		},
		{"checkBucket", checkBucket, []string{"books", " my.books "}, []string{"", "a b", "a/b", `a\b`, "é", long}},
		{
			"checkPrefix", checkPrefix,
			[]string{"", "museion", "museion/books/", "a b"},
			[]string{"/a", "a//b", "../a", ".", `a\b`, "a\nb", long},
		},
	} {
		for _, v := range tt.good {
			if err := tt.check(v); err != nil {
				t.Errorf("%s(%q): %v", tt.name, v, err)
			}
		}
		for _, v := range tt.bad {
			if err := tt.check(v); err == nil {
				t.Errorf("%s(%.40q): no error", tt.name, v)
			}
		}
	}
}

func TestCheckOverlap(t *testing.T) {
	root := t.TempDir()
	install := filepath.Join(root, "museion")
	data := filepath.Join(install, "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		check func(string, string) error
		a, b  string
		ok    bool
	}{
		{"data in installation", checkDataOverlap, data, install, true},
		{"data beside", checkDataOverlap, filepath.Join(root, "other"), install, true},
		{"data with a longer name", checkDataOverlap, install + "-data", install, true},
		{"data is installation", checkDataOverlap, install, install, false},
		{"data around installation", checkDataOverlap, root, install, false},
		{"data is a link around", checkDataOverlap, link, install, false},
		{"new installation under a link", checkDataOverlap, root, filepath.Join(link, "new", "one"), false},
		{"no data folder", checkImportOverlap, root, "", true},
		{"import beside", checkImportOverlap, filepath.Join(root, "books"), data, true},
		{"import is data", checkImportOverlap, data, data, false},
		{"import inside data", checkImportOverlap, filepath.Join(data, "new"), data, false},
		{"import around data", checkImportOverlap, install, data, false},
		{"import through a link", checkImportOverlap, filepath.Join(link, "museion", "data"), data, false},
	} {
		if err := tt.check(tt.a, tt.b); (err == nil) != tt.ok {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

// The container has the user and one group, not the others of the user.
func TestCheckImportDirModeBits(t *testing.T) {
	dir := t.TempDir()
	uid, gid := os.Getuid(), os.Getgid()
	other := uid + 1
	for _, tt := range []struct {
		mode     os.FileMode
		uid, gid int
		fix      string // of the error, or empty for none
	}{
		{0o700, uid, gid, ""},
		{0o750, other, gid, ""},
		{0o755, other, gid + 1, ""},
		{0o750, other, gid + 1, "chmod -R o+rX"},
		{0o705, other, gid, "chmod -R g+rX"},
		{0o077, uid, gid, "chmod -R u+rX"},
	} {
		chmod(t, dir, tt.mode)
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		// A new folder may get the group of its parent.
		if _, owned, ok := owner(info); !ok || owned != gid {
			t.Skip("the folder does not belong to this group")
		}
		err = checkReadableBy(dir, info, tt.uid, tt.gid)
		if (err == nil) != (tt.fix == "") || err != nil && !strings.Contains(err.Error(), tt.fix) {
			t.Errorf("mode %o as %d:%d: %v, want %q", tt.mode, tt.uid, tt.gid, err, tt.fix)
		}
	}
}

func TestCheckNobodyAnswers(t *testing.T) {
	var config net.ListenConfig
	l, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := checkNobodyAnswers(port); err == nil {
		t.Error("a port that answers: no error")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkNobodyAnswers(port); err != nil {
		t.Errorf("a closed port: %v", err)
	}
}

func TestServerEndpoint(t *testing.T) {
	for typed, want := range map[string]string{
		"":                              "",
		"https://s3.example.com/x":      "https://s3.example.com/x",
		"http://rustfs:9000":            "http://rustfs:9000",
		"http://localhost:9000":         "http://host.docker.internal:9000",
		"https://LocalHost./base":       "https://host.docker.internal/base",
		"http://127.9.8.7:9000":         "http://host.docker.internal:9000",
		"http://[::1]:9000":             "http://host.docker.internal:9000",
		"http://[::ffff:127.0.0.1]":     "http://host.docker.internal",
		"http://s3.localhost:80/bucket": "http://host.docker.internal:80/bucket",
	} {
		if got := (s3{Endpoint: typed}).serverEndpoint(); got != want {
			t.Errorf("%s: %q, want %q", typed, got, want)
		}
	}
}

// The folder of RustFS, next to the data folder, is the server's own too.
func TestImportOverlapsTheFolderOfRustFS(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	if err := checkImportOverlap(data+"-rustfs", data); err == nil {
		t.Error("no error")
	}
	if err := checkImportOverlap(data+"-books", data); err != nil {
		t.Error(err)
	}
}
