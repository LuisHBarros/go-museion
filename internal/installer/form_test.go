package installer

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

// screen is what a test expects to see, and how it answers each field:
// "" keeps the value, "=text" types text, "down:2" and "up:1" move in a list,
// "y" and "n" answer yes or no.
type screen struct {
	title   string
	answers []string
}

func unchanged(title string, fields int) screen { return screen{title, make([]string, fields)} }

// scripted answers the screens of a form with key presses, as a user would.
type scripted struct {
	t       *testing.T
	screens []screen
}

func (s *scripted) show(_ context.Context, asked ...field) error {
	t := s.t
	t.Helper()
	if len(s.screens) == 0 {
		t.Fatalf("one screen too many: %s", asked[0].title)
	}
	// The fields as huh takes them, which is how they are asked in accessible mode.
	fields := (&form{}).huhFields(asked)
	next := s.screens[0]
	s.screens = s.screens[1:]
	form := huh.NewForm(huh.NewGroup(fields...)).WithWidth(200)
	drain(form, form.Init())
	send(form, tea.WindowSizeMsg{Width: 200, Height: 60})
	if view := form.View(); !strings.Contains(view, next.title) {
		t.Fatalf("want the screen %q, got:\n%s", next.title, view)
	}
	if len(next.answers) != len(fields) {
		t.Fatalf("%q has %d fields, the script %d", next.title, len(fields), len(next.answers))
	}
	for _, answer := range next.answers {
		typeAnswer(form, answer)
		press(form, tea.KeyEnter, 0)
	}
	if form.State != huh.StateCompleted {
		return errors.New("the screen did not accept the answers:\n" + form.View())
	}
	return nil
}

func typeAnswer(form *huh.Form, answer string) {
	switch {
	case answer == "":
	case answer == "y" || answer == "n":
		press(form, rune(answer[0]), 0)
	case strings.HasPrefix(answer, "="):
		press(form, 'e', tea.ModCtrl) // to the end of the line
		press(form, 'u', tea.ModCtrl) // and remove it
		for _, r := range answer[1:] {
			press(form, r, 0)
		}
	default:
		direction, count, _ := strings.Cut(answer, ":")
		n, _ := strconv.Atoi(count)
		for range n {
			press(form, map[string]rune{"up": tea.KeyUp, "down": tea.KeyDown}[direction], 0)
		}
	}
}

func press(form *huh.Form, code rune, mod tea.KeyMod) {
	msg := tea.KeyPressMsg{Code: code, Mod: mod}
	if mod == 0 && code >= ' ' && code < tea.KeyExtended {
		msg.Text = string(code)
	}
	send(form, msg)
}

func send(form *huh.Form, msg tea.Msg) {
	_, cmd := form.Update(msg)
	drain(form, cmd)
}

// drain runs a command as the program would. A slow one is a timer, such as that of the
// blinking cursor, and is left out.
func drain(form *huh.Form, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-result:
	case <-time.After(20 * time.Millisecond):
		return
	}
	// BatchMsg and the unexported sequence message are both slices of commands.
	if v := reflect.ValueOf(msg); v.Kind() == reflect.Slice && v.Type().Elem() == reflect.TypeFor[tea.Cmd]() {
		for i := range v.Len() {
			next, _ := reflect.TypeAssert[tea.Cmd](v.Index(i))
			drain(form, next)
		}
		return
	}
	if msg != nil {
		send(form, msg)
	}
}

func refuseShort(s string) error {
	if len(s) < 3 {
		return errors.New("too short")
	}
	return nil
}

func formOptions(out io.Writer) Options {
	return Options{Out: out, CheckUsername: refuseShort, CheckEmail: refuseShort, CheckPassword: refuseShort}
}

func scriptedForm(t *testing.T, screens ...screen) (*form, *strings.Builder) {
	t.Helper()
	out := &strings.Builder{}
	f := newForm(formOptions(out))
	f.accessible = false
	s := &scripted{t: t, screens: screens}
	f.show = s.show
	t.Cleanup(func() {
		if len(s.screens) > 0 && !t.Failed() {
			t.Errorf("screens not shown: %v", s.screens)
		}
	})
	return f, out
}

func freePort(t *testing.T) string {
	t.Helper()
	var config net.ListenConfig
	l, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err := errors.Join(err, l.Close()); err != nil {
		t.Fatal(err)
	}
	return port
}

func startAnswers(t *testing.T) answers {
	t.Helper()
	return answers{Dir: filepath.Join(t.TempDir(), "museion"), Port: freePort(t)}
}

func newAccountScreens() []screen {
	return []screen{
		{"Your user name", []string{"= robert ", "=r@example.com"}},
		{"Password", []string{"=hunter2-pw", "=hunter2-pw"}},
	}
}

func keptAccountScreens() []screen {
	return []screen{unchanged("Your user name", 2), unchanged("Password", 2)}
}

func join(parts ...[]screen) []screen {
	var all []screen
	for _, p := range parts {
		all = append(all, p...)
	}
	return all
}

func simpleScreens() []screen {
	return []screen{
		unchanged("Database", 1), unchanged("Where to keep the data", 1), keptLocalStorage(),
		unchanged("Import books", 1), unchanged("Port", 2),
	}
}

var scriptedAccount = account{Username: "robert", Email: "r@example.com", Password: "hunter2-pw"}

func TestFormDefaults(t *testing.T) {
	a := startAnswers(t)
	want := a
	want.DB.Driver, want.ScanInterval, want.Account = driverSQLite, noScan, scriptedAccount
	f, _ := scriptedForm(t, join(simpleScreens(), newAccountScreens(), []screen{unchanged("Is this right?", 1)})...)
	if err := f.settings(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	if a != want {
		t.Errorf("got %+v, want %+v", a, want)
	}
}

// everyScreen answers every question, with every optional branch.
func everyScreen(dataDir, importDir string) []screen {
	return join([]screen{
		{"Database", []string{"down:4"}},
		{"Database server address", []string{"", ""}},
		{"Database name", []string{"", "=librarian", "=db-secret"}},
		{"Where to keep the data", []string{"down:1"}},
		{"Data folder", []string{"=" + dataDir}},
	}, everyStorageScreens(), []screen{
		{"Import books", []string{"y"}},
		{"Folder with books", []string{"=" + importDir}},
		{"Look for new books", []string{"down:1"}},
		{"Port", []string{"", "y"}},
	}, newAccountScreens())
}

func TestFormEverythingThenChange(t *testing.T) {
	dataDir, importDir := filepath.Join(t.TempDir(), "data"), t.TempDir()
	if err := os.Chmod(importDir, 0o755); err != nil {
		t.Fatal(err)
	}
	a := startAnswers(t)
	want := a
	want.DB = database{
		Driver: driverMySQL, External: true, Host: "localhost", Port: "3306",
		Name: "museion", User: "librarian", Password: "db-secret",
	}
	want.DataDir, want.ImportDir, want.ScanInterval, want.Proxy = dataDir, importDir, "24h", true
	want.S3 = everyStorage
	want.Account = scriptedAccount
	// The second round keeps every value.
	again := join([]screen{
		unchanged("Database", 1), unchanged("Database server address", 2), unchanged("Database name", 3),
		unchanged("Where to keep the data", 1), unchanged("Data folder", 1),
	}, keptStorageScreens(), []screen{
		unchanged("Import books", 1), unchanged("Folder with books", 1), unchanged("Look for new books", 1),
		unchanged("Port", 2),
	})
	f, out := scriptedForm(t, join(
		everyScreen(dataDir, importDir), []screen{{"Is this right?", []string{"down:1"}}},
		again, keptAccountScreens(), []screen{unchanged("Is this right?", 1)},
	)...)
	if err := f.settings(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	if a != want {
		t.Errorf("got %+v\nwant %+v", a, want)
	}
	for _, shown := range []string{"my-books", "librarian", dataDir, importDir, "once a day", "robert", "given, not shown"} {
		if !strings.Contains(out.String(), shown) {
			t.Errorf("the summary does not show %q:\n%s", shown, out)
		}
	}
	for _, secret := range []string{"hunter2-pw", "db-secret", "s3-secret", "AKIAEXAMPLE", "\x1b"} {
		if strings.Contains(out.String(), secret) {
			t.Errorf("the output has %q:\n%s", secret, out)
		}
	}
}

func TestFormLeavingABranchClearsIt(t *testing.T) {
	dir := t.TempDir()
	a := startAnswers(t)
	a.DB = database{Driver: driverMySQL, External: true, Host: "h", Port: "3306", Password: "x"}
	a.DataDir, a.ImportDir, a.ScanInterval = filepath.Join(dir, "data"), dir, "1h"
	a.S3 = s3{Kind: storageAmazon, Bucket: "b", SecretKey: "x", AccessKey: "y"}
	f, _ := scriptedForm(t, join([]screen{
		{"Database", []string{"up:4"}},
		{"Where to keep the data", []string{"up:1"}},
		droppedStorage(),
		{"Import books", []string{"n"}},
		unchanged("Port", 2),
	}, newAccountScreens(), []screen{unchanged("Is this right?", 1)})...)
	if err := f.settings(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	if a.DB != (database{Driver: driverSQLite}) || a.DataDir != "" || a.ImportDir != "" ||
		a.ScanInterval != noScan || a.S3 != (s3{}) {
		t.Errorf("values left: %+v", a)
	}
}

func TestFormCancelKeepsTheAnswers(t *testing.T) {
	a := startAnswers(t)
	want := a
	cancel := []screen{{"Is this right?", []string{"down:2"}}}
	f, _ := scriptedForm(t, join(simpleScreens(), newAccountScreens(), cancel)...)
	if err := f.settings(t.Context(), &a); !errors.Is(err, ErrCancelled) {
		t.Fatal(err)
	}
	if a != want {
		t.Errorf("the answers changed: %+v", a)
	}
}

func TestFormAskAgain(t *testing.T) {
	a := startAnswers(t)
	f, out := scriptedForm(t, join(
		[]screen{
			{"Database", []string{"down:3"}},
			{"Database server address", []string{"=db.example.com", ""}},
			{"Database name", []string{"", "", "=pw"}},
		},
		newAccountScreens(),
		askedStorageScreens(),
	)...)
	if err := f.database(t.Context(), &a, "cannot connect"); err != nil {
		t.Fatal(err)
	}
	if err := f.account(t.Context(), &a, "that name is taken"); err != nil {
		t.Fatal(err)
	}
	if err := f.storage(t.Context(), &a, ""); err != nil {
		t.Fatal(err)
	}
	wantDB := database{
		Driver: driverPostgres, External: true, Host: "db.example.com", Port: "5432",
		Name: "museion", User: "museion", Password: "pw",
	}
	if a.DB != wantDB || a.Account != scriptedAccount || a.S3 != askedStorage {
		t.Errorf("got %+v", a)
	}
	for _, problem := range []string{"cannot connect", "that name is taken"} {
		if !strings.Contains(out.String(), problem) {
			t.Errorf("%q was not shown", problem)
		}
	}
}

func TestFormLeavingKeepsTheAnswers(t *testing.T) {
	f := newForm(formOptions(io.Discard))
	f.show = func(context.Context, ...field) error { return ErrCancelled }
	for name, ask := range map[string]func(*answers) error{
		"folder":   func(a *answers) error { return f.folder(t.Context(), a, "") },
		"settings": func(a *answers) error { return f.settings(t.Context(), a) },
		"database": func(a *answers) error { return f.database(t.Context(), a, "") },
		"account":  func(a *answers) error { return f.account(t.Context(), a, "") },
		"storage":  func(a *answers) error { return f.storage(t.Context(), a, "") },
	} {
		var a answers
		if err := ask(&a); !errors.Is(err, ErrCancelled) || a != (answers{}) {
			t.Errorf("%s: %v, %+v", name, err, a)
		}
	}
}

func TestFormFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "library")
	f, _ := scriptedForm(t, screen{"Installation folder", []string{"= " + dir + " "}})
	var a answers
	if err := f.folder(t.Context(), &a, ""); err != nil {
		t.Fatal(err)
	}
	if a.Dir != dir {
		t.Errorf("Dir = %q, want %q", a.Dir, dir)
	}
}

func TestFormRefusesDifferentPasswords(t *testing.T) {
	f, _ := scriptedForm(t, screen{"Password", []string{"=hunter2-pw", "=other-pw"}})
	var password string
	err := f.askPassword(t.Context(), &password)
	if err == nil || !strings.Contains(err.Error(), "not the same") || password != "" {
		t.Errorf("password %q, error %v", password, err)
	}
}

func TestFormChecks(t *testing.T) {
	install := filepath.Join(t.TempDir(), "museion")
	for name, tc := range map[string]struct {
		err error
		ok  bool
	}{
		"host":                 {checkHost("db.example.com"), true},
		"IPv6 host":            {checkHost("::1"), true},
		"host with password":   {checkHost("postgres://u:p@db"), false},
		"no host":              {checkHost(""), false},
		"data inside":          {checkDataPath(install, filepath.Join(install, "data")), true},
		"data is installation": {checkDataPath(install, install), false},
		"no data folder":       {checkDataPath(install, ""), false},
	} {
		if (tc.err == nil) != tc.ok {
			t.Errorf("%s: %v", name, tc.err)
		}
	}
}

func TestFormRefusesImportOverData(t *testing.T) {
	dataDir := t.TempDir()
	f, _ := scriptedForm(t,
		screen{"Import books", []string{"y"}},
		screen{"Folder with books", []string{"=" + dataDir}},
	)
	a := answers{DataDir: dataDir}
	err := f.askImport(t.Context(), &a)
	if err == nil || !strings.Contains(err.Error(), "overlaps") || a.ImportDir != "" {
		t.Errorf("%+v, %v", a, err)
	}
}

func TestFormIntervalKeepsAnUnknownValue(t *testing.T) {
	if n := len(intervalOptions("6h")); n != 4 {
		t.Errorf("%d options for a known value", n)
	}
	if n := len(intervalOptions("30m")); n != 5 {
		t.Errorf("%d options for another value", n)
	}
}

// realForm runs the screens through huh itself, in accessible mode.
func realForm(in io.Reader) (*form, *strings.Builder) {
	out := &strings.Builder{}
	f := newForm(formOptions(out))
	f.accessible, f.in = true, in
	return f, out
}

func TestFormCancelledContextEndsIt(t *testing.T) {
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	f, _ := realForm(reader)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	var a answers
	if err := f.folder(ctx, &a, ""); !errors.Is(err, ErrCancelled) {
		t.Errorf("got %v", err)
	}
	if err := f.folder(ctx, &a, ""); !errors.Is(err, ErrCancelled) {
		t.Errorf("again: %v", err)
	}
}

func TestFormAccessible(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "library")
	f, out := realForm(strings.NewReader(dir + "\n"))
	var a answers
	if err := f.folder(t.Context(), &a, ""); err != nil {
		t.Fatal(err)
	}
	if a.Dir != dir {
		t.Errorf("Dir = %q", a.Dir)
	}
	for _, text := range []string{"The folder that will hold", "[~/museion]"} {
		if !strings.Contains(out.String(), text) {
			t.Errorf("%q is not read out:\n%s", text, out)
		}
	}
}

func TestFormAccessibleEnterKeeps(t *testing.T) {
	a := answers{Dir: filepath.Join(t.TempDir(), "kept")}
	want := a.Dir
	f, _ := realForm(strings.NewReader("\n"))
	if err := f.folder(t.Context(), &a, ""); err != nil {
		t.Fatal(err)
	}
	if a.Dir != want {
		t.Errorf("Dir = %q, want %q", a.Dir, want)
	}
}

// Without a terminal, accessible mode must not install with the defaults.
func TestFormAccessibleInputEnds(t *testing.T) {
	for name, input := range map[string]string{
		"nothing":                "",
		"an answer not listed":   "99\n",
		"half way, then nothing": "1\n",
	} {
		f, _ := realForm(strings.NewReader(input))
		a := startAnswers(t)
		want := a
		if err := f.settings(t.Context(), &a); !errors.Is(err, errNoTerminal) || a != want {
			t.Errorf("%s: %v, %+v", name, err, a)
		}
	}
}

// A password cannot be read from a pipe; huh goes on regardless.
func TestFormAccessiblePasswordNeedsATerminal(t *testing.T) {
	f, _ := realForm(strings.NewReader(strings.Repeat("\n", 20)))
	var password string
	if err := f.askPassword(t.Context(), &password); !errors.Is(err, errNoTerminal) || password != "" {
		t.Errorf("%q, %v", password, err)
	}
}

func TestFormAccessibleKeepsTheDescriptor(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	f, _ := realForm(file)
	var a answers
	if err := f.folder(t.Context(), &a, ""); !errors.Is(err, errNoTerminal) {
		t.Error(err)
	}
	if fd := (fileLineReader{fd: file.Fd}).Fd(); fd != file.Fd() {
		t.Error("another descriptor")
	}
}

func TestNewFormAccessible(t *testing.T) {
	for _, tc := range []struct {
		accessible, term string
		want             bool
	}{{"", "xterm", false}, {"1", "xterm", true}, {"", "dumb", true}} {
		t.Setenv("ACCESSIBLE", tc.accessible)
		t.Setenv("TERM", tc.term)
		if got := newForm(Options{}).accessible; got != tc.want {
			t.Errorf("ACCESSIBLE=%q TERM=%q: %v", tc.accessible, tc.term, got)
		}
	}
}

func TestPrinterDone(t *testing.T) {
	a := answers{Dir: "/srv/my books", Port: "8123", Account: account{Username: "robert", Password: "hunter2-pw"}}
	proxied := a
	proxied.Proxy = true
	for name, tc := range map[string]struct {
		a           answers
		problem     string
		with, lacks []string
	}{
		"local": {
			a, "",
			[]string{
				"http://localhost:8123", "robert", "cd '/srv/my books'", "Only this computer",
				"docker compose stop", "docker compose logs server", "docker compose up -d",
				"museion update", "release", readme,
			},
			[]string{
				"HTTPS proxy", "S3", "hunter2-pw", "\x1b",
				// The steps by hand are for the other installations.
				"MUSEION_VERSION", "compose.postgres.yaml", "compose.rustfs.yaml", "docker compose pull",
			},
		},
		"proxy": {
			proxied, "",
			[]string{"trust", "127.0.0.1:8123", "X-Forwarded-For", "TLS section", "run the installer again"},
			[]string{"Only this computer", "Caddy", "reverse_proxy"},
		},
		"no S3": {a, "access denied", []string{"object storage could not be set up", "access denied", "pick S3 in Settings", "AWS_SECRET_ACCESS_KEY", "IAM role"}, nil},
		"continued installation": {
			answers{Dir: "/srv/m"},
			"",
			[]string{"http://localhost:8000", "cd /srv/m\n"},
			[]string{"Sign in as"},
		},
	} {
		out := &strings.Builder{}
		newPrinter(out).done(tc.a, tc.problem)
		for _, s := range tc.with {
			if !strings.Contains(out.String(), s) {
				t.Errorf("%s: no %q in\n%s", name, s, out)
			}
		}
		for _, s := range tc.lacks {
			if strings.Contains(out.String(), s) {
				t.Errorf("%s: %q in\n%s", name, s, out)
			}
		}
	}
}

func TestPrinterStepAndFail(t *testing.T) {
	out := &strings.Builder{}
	p := newPrinter(out)
	p.step("Files written")
	p.fail("Docker did not start", "line one\n")
	if want := "✓ Files written\n✗ Docker did not start\nline one\n"; out.String() != want {
		t.Errorf("got %q", out)
	}
}

func TestPrinterTexts(t *testing.T) {
	for got, want := range map[string]string{
		databaseText(database{Driver: driverPostgres}):            "PostgreSQL, started next to the server",
		databaseText(database{Driver: driverSQLite}):              "SQLite",
		importText(answers{}):                                     "no folder",
		importText(answers{ImportDir: "/b", ScanInterval: "30m"}): "/b (every 30m)",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// A long folder must not break the box of the summary on a small terminal.
func TestPrinterSummaryFitsTheTerminal(t *testing.T) {
	out := &strings.Builder{}
	long := "/home/someone" + strings.Repeat("/a-rather-long-folder", 8)
	newPrinter(out).summary(answers{Dir: long, DataDir: long, ImportDir: long, DB: database{Driver: driverSQLite}})
	for line := range strings.Lines(out.String()) {
		if n := utf8.RuneCountInString(strings.TrimRight(line, "\n")); n > 80 {
			t.Errorf("%d columns: %q", n, line)
		}
	}
}
