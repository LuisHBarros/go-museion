package installer

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// startCase is an installation as an update can find it.
type startCase struct {
	answers  func(*answers)
	override map[string]fakeService
	prepare  func(t *testing.T, b *updateBench)
	helper   string // the service that the backup needs
	copied   string // of the database in the backup
}

func (tc startCase) bench(t *testing.T) *updateBench {
	t.Helper()
	b := downloadCase{answers: tc.answers, override: tc.override}.bench(t)
	if tc.prepare != nil {
		tc.prepare(t, b)
	}
	return b
}

// are makes the containers of the services, or of all, have the state.
func are(state string, services ...string) func(*testing.T, *updateBench) {
	return func(_ *testing.T, b *updateBench) {
		for name, container := range b.compose.ours {
			if len(services) == 0 || slices.Contains(services, name) {
				container.state = state
			}
		}
	}
}

// startCases are installations of which something does not run.
func startCases() map[string]startCase {
	return map[string]startCase{
		"SQLite, stopped":    {useSQLite, nil, are(stateExited), "server", testSQLite},
		"SQLite, only made":  {useSQLite, nil, are(stateCreated), "server", testSQLite},
		"SQLite, taken down": {useSQLite, nil, takenDown, "server", testSQLite},
		"PostgreSQL, stopped": {
			nil, nil, are(stateExited), "db", testPostgresDump,
		},
		"PostgreSQL, taken down": {nil, nil, takenDown, "db", testPostgresDump},
		"PostgreSQL, without its server": {
			nil, nil, are(stateExited, "server"), "db", testPostgresDump,
		},
		"PostgreSQL, without its database": {
			nil, nil, are(stateExited, "db"), "db", testPostgresDump,
		},
		"MySQL, only made":   {useMySQL, nil, are(stateCreated), "db", testMySQLDump},
		"MySQL, taken down":  {useMySQL, nil, takenDown, "db", testMySQLDump},
		"RustFS, taken down": {useRustFS, nil, takenDown, "server", testSQLite},
		// It is still running, but it is not the server.
		"SQLite, stopped beside compose run": {useSQLite, nil, func(t *testing.T, b *updateBench) {
			are(stateExited)(t, b)
			b.compose.others = append(b.compose.others, fakeContainer{
				project: b.compose.project, service: "server", image: testOldImage, state: stateRunning, oneOff: true,
			})
		}, "server", testSQLite},
		"a database server of the owner, taken down": {useSQLite, ownServer(), takenDown, "", ""},
	}
}

// startsOnly makes the update fail the test if, during the backup, more than the service
// helper was made or started, or that one with another image than before.
func (b *updateBench) startsOnly(t *testing.T, helper string) {
	t.Helper()
	before, project := b.compose.states(), b.project(t)
	b.compose.during = func() {
		for name := range b.compose.ours {
			if _, was := before[name]; !was && name != helper {
				t.Errorf("made the container of %s for the backup", name)
			}
		}
		if got, want := b.compose.image(helper), project.Services[helper].Image; got != want {
			t.Errorf("%s has the image %q during the backup, want %q", helper, got, want)
		}
		for _, began := range b.compose.began {
			if helper != "db" || !strings.HasPrefix(began, "db ") {
				t.Errorf("started %s for the backup", began)
			}
		}
	}
}

func TestUpdateStartsOnlyWhatTheBackupNeeds(t *testing.T) {
	for name, tc := range startCases() {
		t.Run(name, func(t *testing.T) {
			b := tc.bench(t)
			before := b.files(t)
			b.startsOnly(t, tc.helper)
			b.wantsUpdated(t, b.update(t), before)
			backups := b.backups(t)
			if len(backups) != 1 {
				t.Errorf("the backups are %q, want one", backups)
			}
			for _, files := range backups {
				if tc.copied != "" {
					wantsDatabase(t, files, map[string]string{"": tc.copied})
				}
			}
		})
	}
}

func (b *updateBench) wantsSameContainers(t *testing.T, before map[string]string) {
	t.Helper()
	if after := b.compose.states(); !maps.Equal(after, before) {
		t.Errorf("the containers are now\n%q\nwant\n%q\nafter docker %q", after, before, b.docker.calls)
	}
}

var saysThatItStartedAgain = regexp.MustCompile(`(?i)server (did|could|does) not (be )?start|started the (old )?server`)

// wantsPutBack fails unless the update ended with an error that has want, and left all as
// it was. The next one must then make its own backup.
func (b *updateBench) wantsPutBack(t *testing.T, want string, heal func()) {
	t.Helper()
	files, states := b.files(t, testBackupsName), b.compose.states()
	err := b.update(t)
	if err == nil || errors.Is(err, ErrCancelled) || !strings.Contains(err.Error(), want) {
		t.Errorf("update = %v, want an error with %q", err, want)
	}
	if said := b.said(err); !strings.HasPrefix(states["server"], stateRunning) && saysThatItStartedAgain.MatchString(said) {
		t.Errorf("said %q, and no server ran before", said)
	}
	heal()
	b.wantsSameFiles(t, files)
	b.wantsSameContainers(t, states)
	backups := b.backups(t)
	b.compose.during = nil
	b.wantsUpdated(t, b.update(t), files)
	b.wantsSameBackups(t, backups)
	if made := b.newBackups(t, backups); len(made) != 1 {
		t.Errorf("the next update made the backups %q, want one", made)
	}
}

func TestUpdatePutsBackAfterAFailedBackup(t *testing.T) {
	const message = "no space left on device"
	for name, tc := range startCases() {
		if tc.helper == "" {
			continue // there is nothing to copy
		}
		t.Run(name, func(t *testing.T) {
			b := tc.bench(t)
			b.compose.onDump = func(io.Writer) error { return errors.New(message) }
			b.compose.onCopy = func(string) error { return errors.New(message) }
			b.wantsPutBack(t, message, func() { b.compose.onDump, b.compose.onCopy = nil, nil })
		})
	}
	t.Run("SQLite, stopped, only its journal", func(t *testing.T) {
		b := startCases()["SQLite, stopped"].bench(t)
		copyFails(testSQLitePath+"-journal")(t, b)
		b.wantsPutBack(t, message, func() { b.compose.onCopy = nil })
	})
}

func TestUpdatePutsBackWhatDoesNotStart(t *testing.T) {
	refused := errors.New("port is already allocated")
	for name, tc := range map[string]struct {
		start string // of startCases
		fail  func(b *updateBench)
		want  string
	}{
		"a stopped database":         {"PostgreSQL, stopped", func(b *updateBench) { b.compose.sick = []string{"db"} }, "unhealthy"},
		"a new database":             {"PostgreSQL, taken down", func(b *updateBench) { b.compose.sick = []string{"db"} }, "unhealthy"},
		"a database that is refused": {"MySQL, taken down", func(b *updateBench) { b.compose.onStart = func(string) error { return refused } }, refused.Error()},
		"beside a running server": {
			"PostgreSQL, without its database", func(b *updateBench) { b.compose.sick = []string{"db"} }, "unhealthy",
		},
		"a server that cannot be made": {
			"SQLite, taken down", func(b *updateBench) { b.compose.onMake = func(string) error { return refused } }, refused.Error(),
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := startCases()[tc.start].bench(t)
			tc.fail(b)
			b.wantsPutBack(t, tc.want, func() { b.compose.sick, b.compose.onStart, b.compose.onMake = nil, nil, nil })
		})
	}
}

// sicken makes the database run without being healthy.
func (b *updateBench) sicken() {
	b.compose.ours["db"].health = "unhealthy"
	b.compose.sick = []string{"db"}
}

// Docker does not start a server again whose database is not healthy.
func TestUpdateKeepsTheServerBesideAnUnhealthyDatabase(t *testing.T) {
	for name, answers := range map[string]func(*answers){"PostgreSQL": nil, "MySQL": useMySQL} {
		t.Run(name, func(t *testing.T) {
			b := startCase{answers: answers}.bench(t)
			b.sicken()
			b.compose.onStop = func() error {
				if !b.compose.runs("server") {
					t.Error("stopped the server before the database was ready")
				}
				return nil
			}
			b.wantsPutBack(t, "unhealthy", func() { b.compose.sick, b.compose.onStop = nil, nil })
		})
	}
	t.Run("since the dump", func(t *testing.T) {
		b := startCase{}.bench(t)
		b.compose.onDump = func(io.Writer) error {
			b.sicken()
			return errors.New("no space left on device")
		}
		b.wantsPutBack(t, "no space left on device", func() { b.compose.sick, b.compose.onDump = nil, nil })
	})
}

// allCases are startCases and installations that run.
func allCases() map[string]startCase {
	cases := startCases()
	cases["SQLite, running"] = startCase{useSQLite, nil, nil, "server", testSQLite}
	cases["PostgreSQL, running"] = startCase{nil, nil, nil, "db", testPostgresDump}
	return cases
}

// The backup is finished then, but the next update must not take it for its own.
func TestUpdatePutsBackIfItCannotWriteTheRecord(t *testing.T) {
	for name, tc := range allCases() {
		t.Run(name, func(t *testing.T) {
			b := tc.bench(t)
			record := filepath.Join(b.dir, testRecordName)
			b.compose.onPull = func(string) error { return os.MkdirAll(filepath.Join(record, "in the way"), 0o700) }
			b.wantsPutBack(t, testRecordName, func() {
				b.compose.onPull = nil
				if err := os.RemoveAll(record); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestUpdateStopsIfItCannotSeeTheContainers(t *testing.T) {
	b := downloadCase{}.bench(t)
	before, states := b.files(t), b.compose.states()
	b.compose.onList = func() error { return errors.New("the daemon went away") }
	if err := b.update(t); err == nil || !strings.Contains(err.Error(), "the daemon went away") {
		t.Errorf("update = %v, want that docker did not answer", err)
	}
	b.wantsOnlyDownloads(t, before)
	b.wantsSameContainers(t, states)
}

// has makes data all that the server has.
func has(data map[string]string) func(*testing.T, *updateBench) {
	return func(_ *testing.T, b *updateBench) { b.compose.data = data }
}

func TestUpdateWithoutADatabaseYet(t *testing.T) {
	empty := map[string]string{testSQLitePath: ""}
	for name, tc := range map[string]struct {
		start string
		data  map[string]string
		also  func(b *updateBench)
	}{
		"nothing, taken down":       {"SQLite, taken down", nil, func(*updateBench) {}},
		"nothing, only made":        {"SQLite, only made", nil, func(*updateBench) {}},
		"nothing, running":          {"SQLite, running", nil, func(*updateBench) {}},
		"an empty file":             {"SQLite, stopped", empty, func(*updateBench) {}},
		"folders":                   {"SQLite, stopped", nil, func(b *updateBench) { b.compose.folders = []string{"/data/books/covers"} }},
		"folders and an empty file": {"SQLite, taken down", empty, func(b *updateBench) { b.compose.folders = []string{"/data/books"} }},
		"nothing, with RustFS":      {"RustFS, taken down", nil, func(*updateBench) {}},
	} {
		t.Run(name, func(t *testing.T) {
			b := allCases()[tc.start].bench(t)
			has(tc.data)(t, b)
			tc.also(b)
			before, kept := b.files(t), b.contents(t, []string{envFile, composeFile})
			err := b.update(t)
			b.wantsUpdated(t, err, before)
			if said := b.said(err); !regexp.MustCompile(`(?i)no database`).MatchString(said) {
				t.Errorf("said %q, want that there is no database yet", said)
			}
			backups := b.backups(t)
			if len(backups) != 1 {
				t.Errorf("the backups are %q, want one", backups)
			}
			for _, files := range backups {
				wantsContents(t, files, kept)
			}
		})
	}
}

// A wrong DB_NAME, or a file that was lost, is no empty installation.
func TestUpdateDoesNotTakeALostDatabaseForNone(t *testing.T) {
	named := func(name string) map[string]fakeService {
		service := fakeService{Environment: map[string]string{"DB_NAME": name}}
		return map[string]fakeService{"server": service, "migrate": service}
	}
	database := map[string]string{testSQLitePath: testSQLite}
	for name, tc := range map[string]struct {
		override map[string]fakeService
		data     map[string]string
		also     func(b *updateBench)
	}{
		"another name":           {override: named("/data/books.db"), data: database},
		"another folder":         {override: named("/data/db/museion.db"), data: database},
		"a relative name":        {override: named("books.db"), data: database},
		"a book":                 {data: map[string]string{testBook: "a book"}},
		"a book and no content":  {data: map[string]string{testBook: "a book", testSQLitePath: ""}},
		"only its journal":       {data: map[string]string{testSQLitePath + "-journal": "half a change"}},
		"no content and its log": {data: map[string]string{testSQLitePath: "", testSQLitePath + "-wal": "the last changes"}},
		"a link":                 {also: func(b *updateBench) { b.compose.links = []string{"/data/books"} }},
		"a library":              {also: func(b *updateBench) { b.compose.books = 100 }},
		"no answer": {also: func(b *updateBench) {
			b.compose.onArchive = func() error { return errors.New("the daemon went away") }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			b := startCase{answers: useSQLite, override: tc.override, prepare: takenDown}.bench(t)
			has(tc.data)(t, b)
			if tc.also != nil {
				tc.also(b)
			}
			b.wantsPutBack(t, "backup", func() {
				if b.compose.readAll {
					t.Error("read the whole library to know that there is one")
				}
				b.compose.links, b.compose.books, b.compose.onArchive = nil, 0, nil
				b.compose.data = map[string]string{testSQLitePath: testSQLite, "/data/books.db": testSQLite, "/data/db/museion.db": testSQLite}
			})
		})
	}
}

// interrupting is a runner whose user presses Ctrl+C at the moment number at. Each command
// has three: before it, after it when docker says that it was interrupted, and after it when
// docker had ended well. Each write to the terminal is one too.
type interrupting struct {
	runner
	at, now int
	begun   bool // the moments count
	cancel  context.CancelFunc
}

func (i *interrupting) moment() bool {
	if !i.begun {
		return false
	}
	i.now++
	if i.now != i.at {
		return false
	}
	i.cancel()
	return true
}

func (i *interrupting) around(ctx context.Context, run func() error) error {
	if i.moment(); ctx.Err() != nil {
		return ctx.Err()
	}
	err := run()
	if i.moment() {
		return ctx.Err()
	}
	i.moment()
	return err
}

func (i *interrupting) output(ctx context.Context, dir string, args ...string) (out string, err error) {
	err = i.around(ctx, func() (err error) {
		out, err = i.runner.output(ctx, dir, args...)
		return err
	})
	return out, err
}

func (i *interrupting) show(ctx context.Context, dir string, args ...string) error {
	return i.around(ctx, func() error { return i.runner.show(ctx, dir, args...) })
}

func (i *interrupting) stream(ctx context.Context, dir string, w io.Writer, args ...string) error {
	return i.around(ctx, func() error { return i.runner.stream(ctx, dir, w, args...) })
}

// noticing calls moment at each write.
type noticing struct {
	io.Writer
	moment func() bool
}

func (n noticing) Write(data []byte) (int, error) {
	n.moment()
	return n.Writer.Write(data)
}

// updateInterrupted updates with a Ctrl+C at the moment number at, counted from the
// confirmation. version is the one that .env had then, or "" if the update had ended before.
func (b *updateBench) updateInterrupted(t *testing.T, at int) (version string, err error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	run, out, confirm := b.in.runner, b.in.out, b.questions.confirm
	i := &interrupting{runner: run, at: at, cancel: func() { version = b.env(t, "MUSEION_VERSION"); cancel() }}
	b.in.runner, b.in.out = i, newPrinter(noticing{b.out, i.moment})
	b.questions.confirm = func() error { i.begun = true; return nil }
	err = b.updateWith(ctx, t)
	b.in.runner, b.in.out, b.questions.confirm = run, out, confirm
	return version, err
}

// wantsSafe fails unless an update that was interrupted when .env had the version left all
// as it was, or, if that was the new one, a half switched installation. The next update must
// then end well with the right backup.
func (b *updateBench) wantsSafe(t *testing.T, err error, version string, files, states map[string]string) {
	t.Helper()
	if version == "1.2.3" {
		if !errors.Is(err, ErrCancelled) {
			t.Errorf("update = %v, want ErrCancelled", err)
		}
		b.wantsSameFiles(t, files)
		b.wantsSameContainers(t, states)
		backups := b.backups(t)
		b.wantsUpdated(t, b.update(t), files)
		if made := b.newBackups(t, backups); len(made) != 1 {
			t.Errorf("the next update made the backups %q, want one", made)
		}
		return
	}
	if _, unfinished := b.record(t); !unfinished {
		b.wantsNewFiles(t, files)
		b.wantsAllRun(t)
		return
	}
	b.wantsHalfSwitched(t, err)
	b.wantsFinished(t, files)
}

func TestUpdateInterruptedAnywhere(t *testing.T) {
	for _, name := range []string{"SQLite, taken down", "SQLite, running", "PostgreSQL, stopped", "PostgreSQL, running"} {
		t.Run(name, func(t *testing.T) {
			for at := 1; at < 1000 && !t.Failed(); at++ {
				b := allCases()[name].bench(t)
				files, states := b.files(t), b.compose.states()
				version, err := b.updateInterrupted(t, at)
				if version == "" {
					b.wantsUpdated(t, err, files)
					return
				}
				b.wantsSafe(t, err, version, files, states)
				if t.Failed() {
					t.Logf("after Ctrl+C at the moment %d; docker %q", at, b.docker.calls)
				}
			}
		})
	}
}
