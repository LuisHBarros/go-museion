package installer

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testUnfinished = "1.2.3-to-1.3.0-20261230T120000Z"

// records writes the record of an update.
func (b *updateBench) records(t *testing.T, record testRecord) {
	t.Helper()
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	b.addFiles(t, map[string]string{testRecordName: string(data)})
}

// unfinished leaves the folder as an update from 1.2.3 to version that was killed when it had
// switched only the version. Its backup is testUnfinished, and the old server is stopped.
func (b *updateBench) unfinished(t *testing.T, version string) {
	t.Helper()
	b.addFiles(t, map[string]string{
		testBackupsName + "/" + testUnfinished + "/museion.sql": "from before the update",
		testBackupsName + "/" + testUnfinished + "/" + envFile:  "MUSEION_VERSION=1.2.3",
	})
	b.records(t, testRecord{"1.2.3", version, testBackupsName + "/" + testUnfinished})
	b.setEnv(t, "MUSEION_VERSION", version)
	b.compose.ours["server"].state = stateExited
}

// serverIs makes the container of the server have the image and the state.
func serverIs(image, state, health string) func(*testing.T, *updateBench) {
	return func(_ *testing.T, b *updateBench) {
		b.compose.ours["server"] = &fakeContainer{image: image, state: state, health: health}
	}
}

func takenDown(_ *testing.T, b *updateBench) { b.compose.ours = map[string]*fakeContainer{} }

func TestUpdateFinishesAnUnfinishedOne(t *testing.T) {
	newFiles := func(names ...string) func(*testing.T, *updateBench) {
		return func(t *testing.T, b *updateBench) {
			t.Helper()
			for _, name := range names {
				b.addFiles(t, map[string]string{name: b.expectedFile(t, name)})
			}
		}
	}
	for name, prepare := range map[string]func(*testing.T, *updateBench){
		"only the version is new":       newFiles(),
		"some files are new":            newFiles(composeFile),
		"the server never started":      newFiles(composeFile, postgresFile),
		"the new server is stopped":     serverIs(testNewImage, stateExited, ""),
		"the new server is made":        serverIs(testNewImage, stateCreated, ""),
		"the new server is not healthy": serverIs(testNewImage, stateRunning, "unhealthy"),
		"the new server still starts":   serverIs(testNewImage, stateRunning, "starting"),
		"the owner started the old one": serverIs(testOldImage, stateRunning, "healthy"),
		"the owner took it down":        takenDown,
		// The new image runs, but it is not the server.
		"compose run": func(_ *testing.T, b *updateBench) {
			b.compose.others = append(b.compose.others, fakeContainer{
				project: b.compose.project, service: "server", image: testNewImage, state: stateRunning, health: "healthy", oneOff: true,
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := downloadCase{}.bench(t)
			b.unfinished(t, "1.3.0")
			prepare(t, b)
			before := b.files(t)
			b.wantsFinished(t, before)
			b.wantsSaid(t, nil, testUnfinished)
		})
	}
}

func TestUpdateAsksBeforeItFinishes(t *testing.T) {
	b := downloadCase{}.bench(t)
	b.unfinished(t, "1.3.0")
	before := b.files(t)
	b.questions.confirm = func() error { return ErrCancelled }
	if err := b.update(t); !errors.Is(err, ErrCancelled) || len(b.questions.confirmed) != 1 {
		t.Errorf("update = %v after the confirmations %q, want ErrCancelled after one", err, b.questions.confirmed)
	}
	b.wantsUntouched(t, before)
}

// The update was killed after the server ran, and before it removed the record.
func TestUpdateAfterOneThatOnlyLeftItsRecord(t *testing.T) {
	for name, image := range map[string]string{"the usual image": testImage, "another registry": testMirror} {
		t.Run(name, func(t *testing.T) {
			own := fakeService{Image: image + ":${MUSEION_VERSION}"}
			b := downloadCase{override: map[string]fakeService{"server": own, "migrate": own}}.bench(t)
			b.unfinished(t, "1.3.0")
			serverIs(image+":1.3.0", stateRunning, "healthy")(t, b)
			want := b.files(t)
			delete(want, filepath.Join(b.dir, testRecordName))
			if err := b.update(t); err != nil || !strings.Contains(b.said(err), "already has version 1.3.0") {
				t.Errorf("update = %v and said %q, want that there is nothing to do", err, b.out)
			}
			b.wantsUntouched(t, want)
		})
	}
	t.Run("then a newer version", func(t *testing.T) {
		b := downloadCase{}.bench(t)
		b.unfinished(t, "1.3.0")
		serverIs(testNewImage, stateRunning, "healthy")(t, b)
		b.in.opts.Version = "1.4.0"
		b.wantsNewBackup(t, "1.3.0-to-1.4.0-")
	})
}

// wantsNewBackup updates, which must make a backup with a name that begins with prefix, and
// keep the others.
func (b *updateBench) wantsNewBackup(t *testing.T, prefix string) {
	t.Helper()
	before, backups := b.files(t), b.backups(t)
	b.wantsUpdated(t, b.update(t), before)
	b.wantsSameBackups(t, backups)
	made := b.newBackups(t, backups)
	if len(made) != 1 || !strings.HasPrefix(made[0], prefix) || !slices.Contains(b.compose.backedUp, "a dump") {
		t.Errorf("made the backups %q and copied %q, want one of the database that begins with %s", made, b.compose.backedUp, prefix)
	}
}

// The data can have changed since: the old backup does not do for the next update.
func TestUpdateAfterTheUserWentBack(t *testing.T) {
	b := downloadCase{}.bench(t)
	b.unfinished(t, "1.3.0")
	b.setEnv(t, "MUSEION_VERSION", "1.2.3")
	b.compose.ours["server"].state = stateRunning
	b.wantsNewBackup(t, "1.2.3-to-1.3.0-")
}

func TestUpdateToANewerOneThanTheUnfinished(t *testing.T) {
	bench := func(t *testing.T) *updateBench {
		b := downloadCase{}.bench(t)
		b.unfinished(t, "1.3.0")
		b.in.opts.Version = "1.4.0"
		return b
	}
	t.Run("works", func(t *testing.T) { bench(t).wantsNewBackup(t, "1.3.0-to-1.4.0-") })

	// The first backup is the only one from before the migrations that failed.
	t.Run("does not start", func(t *testing.T) {
		b := bench(t)
		before := b.files(t)
		b.compose.sick = []string{"server"}
		err := b.update(t)
		folder := b.wantsHalfSwitched(t, err)
		if folder == testUnfinished {
			t.Errorf("the record has the earlier backup %s, want the new one", folder)
		}
		b.wantsSaid(t, err, testUnfinished)
		b.wantsFinished(t, before)
	})

	// Then the first one is still unfinished.
	t.Run("has no backup", func(t *testing.T) {
		b := bench(t)
		before, states, backups := b.files(t, testBackupsName), b.compose.states(), b.backups(t)
		b.compose.onDump = func(io.Writer) error { return errors.New("connection lost") }
		if err := b.update(t); err == nil || !strings.Contains(err.Error(), "connection lost") {
			t.Errorf("update = %v, want that the dump failed", err)
		}
		b.wantsSameFiles(t, before)
		b.wantsSameBackups(t, backups)
		if after := b.compose.states(); !maps.Equal(after, states) {
			t.Errorf("the containers are %q, want %q", after, states)
		}
		b.compose.onDump = nil
		b.in.opts.Version = "1.3.0"
		b.wantsFinished(t, before)
	})
}

// twiceUnfinished is an update to 1.4.0 that did not start, after one to 1.3.0 that did not
// finish. Only testUnfinished is from before all migrations. It returns the later backup.
func twiceUnfinished(t *testing.T) (b *updateBench, later string) {
	t.Helper()
	b = downloadCase{}.bench(t)
	b.unfinished(t, "1.3.0")
	b.in.opts.Version = "1.4.0"
	b.compose.sick = []string{"server"}
	later = b.wantsHalfSwitched(t, b.update(t))
	b.out.Reset()
	return b, later
}

// The later backup can have half a migration: whoever goes back needs the earlier one.
func TestUpdateNamesTheEarlierBackupUntilItIsFinished(t *testing.T) {
	names := func(t *testing.T, b *updateBench, err error, backups ...string) {
		t.Helper()
		for _, backup := range backups {
			b.wantsSaid(t, err, backup)
		}
	}
	t.Run("does not start again", func(t *testing.T) {
		b, later := twiceUnfinished(t)
		for range 2 {
			b.out.Reset()
			err := b.update(t)
			if err == nil {
				t.Fatal("update = nil, want that the server is not healthy")
			}
			names(t, b, err, testUnfinished, later)
		}
	})
	t.Run("then finishes", func(t *testing.T) {
		b, later := twiceUnfinished(t)
		b.compose.sick = nil
		before := b.files(t)
		b.wantsFinished(t, before)
		names(t, b, nil, testUnfinished, later)
	})
	t.Run("then a newer one", func(t *testing.T) {
		b, later := twiceUnfinished(t)
		b.in.opts.Version = "1.5.0"
		for range 2 {
			b.out.Reset()
			err := b.update(t)
			if err == nil {
				t.Fatal("update = nil, want that the server is not healthy")
			}
			names(t, b, err, testUnfinished, later)
		}
	})
}

// onlyRecorded is an update to 1.4.0 that was killed when it had written its record, and before
// the version, after one to 1.3.0 that did not finish. It returns the later backup.
func onlyRecorded(t *testing.T) (b *updateBench, later string) {
	t.Helper()
	b = downloadCase{}.bench(t)
	b.unfinished(t, "1.3.0")
	old := map[string]string{}
	for _, name := range []string{envFile, composeFile, postgresFile} {
		old[name] = b.contents(t, []string{name})[0]
	}
	b.in.opts.Version = "1.4.0"
	b.compose.sick = []string{"server"}
	later = b.wantsHalfSwitched(t, b.update(t))
	b.addFiles(t, old)
	b.compose.sick = nil
	serverIs(testOldImage, stateExited, "")(t, b)
	b.compose.backedUp = nil
	b.out.Reset()
	return b, later
}

func TestUpdateAfterANewerOneThatOnlyWroteItsRecord(t *testing.T) {
	bench := func(t *testing.T) *updateBench {
		t.Helper()
		b, _ := onlyRecorded(t)
		return b
	}
	t.Run("the same version", func(t *testing.T) {
		b := bench(t)
		b.in.opts.Version = "1.3.0"
		before := b.files(t)
		b.wantsFinished(t, before)
		b.wantsSaid(t, nil, testUnfinished)
	})
	t.Run("the newer version", func(t *testing.T) {
		b := bench(t)
		b.wantsNewBackup(t, "1.3.0-to-1.4.0-")
		b.wantsSaid(t, nil, testUnfinished)
	})
	t.Run("the newer version does not start", func(t *testing.T) {
		b := bench(t)
		b.compose.sick = []string{"server"}
		b.wantsSaid(t, b.update(t), testUnfinished)
	})
}

// Nobody knows then whether there is a backup from before the update.
func TestUpdateStopsAtABadRecord(t *testing.T) {
	text := func(content string) func(*testing.T, *updateBench) {
		return func(t *testing.T, b *updateBench) {
			b.unfinished(t, "1.3.0")
			b.addFiles(t, map[string]string{testRecordName: content})
		}
	}
	for _, tt := range []refusalCase{
		{name: "no JSON", want: []string{testRecordName}, prepare: text("update")},
		{name: "empty", want: []string{testRecordName}, prepare: text("")},
		{name: "cut", want: []string{testRecordName}, prepare: text(`{"from":"1.2.3","to":"1.3`)},
		{name: "without values", want: []string{testRecordName}, prepare: text("{}")},
		{name: "the backup is gone", want: []string{"1.2.3-to-1.3.0-gone"}, prepare: func(t *testing.T, b *updateBench) {
			b.unfinished(t, "1.3.0")
			b.records(t, testRecord{"1.2.3", "1.3.0", testBackupsName + "/1.2.3-to-1.3.0-gone"})
		}},
	} {
		tt.from, tt.to = "1.2.3", "1.3.0"
		t.Run(tt.name, tt.run)
	}
}
