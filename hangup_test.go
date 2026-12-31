//go:build unix

package main

import (
	"errors"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	runsOld = "running ghcr.io/luishbarros/go-museion:1.2.3"
	runsNew = "running ghcr.io/luishbarros/go-museion:1.3.0"

	backupsFolder = "update-backups"
	updateRecord  = ".museion-update.json"
	setupToken    = "SETUPTOKEN234567"
)

// fakeDocker is a docker that knows one installation with SQLite, whose server is in the file
// server: its state and its image. It is a program of its own, so a signal ends it as it ends
// the real one.
//
// Each file gate.N has a pattern. The first command that matches that of the first gate still
// unused makes the file held.N, and goes on once there is a file open.N.
const fakeDocker = `#!/bin/sh
here=${0%/*}
trap 'exit 130' INT TERM

for n in 1 2 3; do
	[ -f "$here/gate.$n" ] || break
	[ -f "$here/held.$n" ] && continue
	pattern=$(cat "$here/gate.$n")
	case "$*" in
	$pattern)
		: >"$here/held.$n"
		tries=0
		while [ ! -f "$here/open.$n" ]; do
			tries=$((tries + 1))
			[ "$tries" -lt 600 ] || exit 1 # nobody waits for it any more
			sleep 0.05
		done
		;;
	esac
	break
done

image() { echo "ghcr.io/luishbarros/go-museion:$(sed -n 's/^MUSEION_VERSION=//p' "$1")"; }
config() {
	printf '{"name":"museion","services":{"migrate":{"image":"%s"},"server":{"image":"%s",' "$(image "$1")" "$(image "$1")"
	printf '"environment":{"DB_DRIVER":"sqlite","DB_NAME":"/data/museion.db"}}}}\n'
}
state= made=
[ -f "$here/server" ] && read -r state made <"$here/server"
becomes() { echo "$1 ${made:-$(image .env)}" >"$here/server"; }
# Docker ends if nobody reads what it says, also if its parent ignores SIGPIPE.
says() {
	echo "$1" || exit 141
	echo "$1" >&2 || exit 141
}

case "$*" in
version* | "compose version"*) echo 29.0.0 ;;
"compose up --help") echo --wait-timeout ;;
"compose ls"*) echo '[]' ;;
"compose --project-directory "*/probe.yaml*) echo '{"services":{"probe":{"environment":{"FILES":"compose.yaml"}}}}' ;;
"compose --project-directory "*" config "*) config "$5" ;;
"compose config"*) config .env ;;
"image inspect"*) exit 1 ;;
pull*) ;;
ps*)
	case $state in
	"") ;;
	running) echo "server|False|running|Up 5 seconds (healthy)|$made" ;;
	*) echo "server|False|$state|Exited (0) 5 seconds ago|$made" ;;
	esac
	;;
"compose stop server")
	says "Container museion-server-1 Stopping"
	[ -z "$state" ] || becomes exited
	;;
"compose cp server:/data/museion.db "*) printf 'SQLite format 3\000 a book' >"$4" ;;
"compose cp "*)
	echo "Could not find the file $3" >&2
	exit 1
	;;
"compose up "*--no-start*) [ -n "$state" ] || becomes created ;;
"compose up "*--no-recreate*)
	says "Container museion-server-1 Starting"
	becomes running
	;;
"compose up "*)
	says "Container museion-server-1 Recreate"
	made=
	becomes running
	;;
"compose rm "*)
	says "Container museion-server-1 Removing"
	rm -f "$here/server"
	;;
"compose logs"*) ;;
*)
	echo "unexpected: docker $*" >&2
	exit 1
	;;
esac
`

// hangupBench is an installation of version 1.2.3 that runs, on a machine with fakeDocker.
type hangupBench struct {
	home, dir, docker string
}

func newHangupBench(t *testing.T) *hangupBench {
	t.Helper()
	home := t.TempDir()
	b := &hangupBench{home: home, dir: filepath.Join(home, "museion"), docker: filepath.Join(home, "docker")}
	for path, content := range map[string]string{
		filepath.Join(b.dir, ".env"): "# Written by museion install.\nCOMPOSE_FILE=compose.yaml\nCOMPOSE_PROJECT_NAME=museion\n" +
			"MUSEION_VERSION=1.2.3\nSETUP_TOKEN=" + setupToken + "\n",
		filepath.Join(b.dir, "compose.yaml"): "services: {} # of 1.2.3\n",
		filepath.Join(b.docker, "server"):    runsOld + "\n",
	} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(b.docker, "docker"), []byte(fakeDocker), 0o700); err != nil {
		t.Fatal(err)
	}
	hearHangups(t)
	return b
}

// hearHangups gives the processes of the test the usual action of SIGHUP, also if the test
// itself was started with nohup.
func hearHangups(t *testing.T) {
	t.Helper()
	heard := make(chan os.Signal, 1)
	signal.Notify(heard, syscall.SIGHUP)
	t.Cleanup(func() { signal.Stop(heard) })
}

// server is the state and the image of the container of the server, or "" without one.
func (b *hangupBench) server(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(b.docker, "server"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

// files has all that is in the installation folder, but for the empty folder of the backups.
func (b *hangupBench) files(t *testing.T) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(b.dir, func(path string, d fs.DirEntry, err error) error {
		name := strings.TrimPrefix(path, b.dir+"/")
		if err != nil || path == b.dir || name == backupsFolder {
			return err
		}
		if d.IsDir() {
			found[name] = "a folder"
			return nil
		}
		data, err := os.ReadFile(path)
		found[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// process is a museion in a process group of its own, as a shell gives each command.
type process struct {
	*exec.Cmd
	docker string // the folder of fakeDocker
	out    string // the file with what it printed
	ended  chan struct{}
}

func startProcess(t *testing.T, cmd *exec.Cmd) *process {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	// A file, as a terminal is one: docker then writes to it itself.
	if cmd.Stdout == nil {
		cmd.Stdout, cmd.Stderr = out, out
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &process{Cmd: cmd, out: out.Name(), ended: make(chan struct{})}
	go func() {
		defer close(p.ended)
		_ = cmd.Wait() // the state of the process says it all
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // also a docker that still waits
		<-p.ended
		_ = out.Close()
	})
	return p
}

// update starts an update to 1.3.0 with the answers. Docker waits at the gates, in their order.
func (b *hangupBench) update(t *testing.T, answers string, gates ...string) *process {
	t.Helper()
	return b.start(t, b.command(t, answers, gates...))
}

func (b *hangupBench) command(t *testing.T, answers string, gates ...string) *exec.Cmd {
	t.Helper()
	for n := range 3 {
		for _, name := range []string{"gate.", "held.", "open."} {
			if err := os.RemoveAll(filepath.Join(b.docker, name+strconv.Itoa(n+1))); err != nil {
				t.Fatal(err)
			}
		}
	}
	for n, pattern := range gates {
		if err := os.WriteFile(filepath.Join(b.docker, "gate."+strconv.Itoa(n+1)), []byte(pattern), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := serverCommand(t, versionEnv+"=v1.3.0", "ACCESSIBLE=1", "TERM=xterm", "HOME="+b.home,
		"PATH="+b.docker+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Args = append(cmd.Args, "update")
	// It stays open, as a terminal: without an answer, the update waits.
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.Write([]byte(answers)); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func (b *hangupBench) start(t *testing.T, cmd *exec.Cmd) *process {
	t.Helper()
	p := startProcess(t, cmd)
	p.docker = b.docker
	return p
}

func (p *process) said(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(p.out)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// until waits for something that the process does.
func (p *process) until(t *testing.T, what string, done func() bool) {
	t.Helper()
	for !done() {
		select {
		case <-p.ended:
			t.Fatalf("ended with %s before %s; output:\n%s", p.ProcessState, what, p.said(t))
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// waitsAt waits until docker is at the gate number n.
func (p *process) waitsAt(t *testing.T, n int) {
	t.Helper()
	p.until(t, "docker came to gate "+strconv.Itoa(n), func() bool {
		_, err := os.Stat(filepath.Join(p.docker, "held."+strconv.Itoa(n)))
		return err == nil
	})
}

func (p *process) opens(t *testing.T, n int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(p.docker, "open."+strconv.Itoa(n)), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// signals sends a signal to the process and the docker that it runs, as a terminal does.
func (p *process) signals(t *testing.T, s syscall.Signal) {
	t.Helper()
	if err := syscall.Kill(-p.Process.Pid, s); err != nil {
		t.Errorf("send %s: %v", s, err)
	}
}

// exits fails unless the process ends by itself with the code.
func (p *process) exits(t *testing.T, code int) {
	t.Helper()
	<-p.ended
	said := p.said(t)
	if got := p.ProcessState.ExitCode(); got != code {
		t.Errorf("ended with %s, want exit status %d; output:\n%s", p.ProcessState, code, said)
	}
	if strings.Contains(said, setupToken) {
		t.Errorf("the output has the setup token:\n%s", said)
	}
}

// An SSH connection that is lost, or a terminal that is closed. SIGHUP can come from the shell
// and from the kernel, so also while the update cleans up.
func TestUpdateHangup(t *testing.T) {
	const confirmed = "~/museion\ny\n"
	hangup, interrupt := syscall.SIGHUP, syscall.SIGINT
	for name, tc := range map[string]struct {
		signal syscall.Signal
		gates  []string // the signal comes at each of them
		down   bool     // there is no container before
	}{
		"during the download":                {hangup, []string{"pull *"}, false},
		"while the server stops":             {hangup, []string{"compose stop *"}, false},
		"during the backup":                  {hangup, []string{"compose cp *"}, false},
		"again before the old server starts": {hangup, []string{"compose cp *", "compose stop *"}, false},
		"again while the old server starts":  {hangup, []string{"compose cp *", "compose up *"}, false},
		"at each step":                       {hangup, []string{"compose stop *", "compose stop *", "compose up *"}, false},
		"again while a container is removed": {hangup, []string{"compose cp *", "compose rm *"}, true},
		"Ctrl+C":                             {interrupt, []string{"compose cp *"}, false},
		"SIGTERM":                            {syscall.SIGTERM, []string{"compose cp *"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newHangupBench(t)
			if tc.down {
				if err := os.Remove(filepath.Join(b.docker, "server")); err != nil {
					t.Fatal(err)
				}
			}
			files, server := b.files(t), b.server(t)
			p := b.update(t, confirmed, tc.gates...)
			for i := range tc.gates {
				p.waitsAt(t, i+1)
				p.signals(t, tc.signal)
				if i > 0 { // the first one is what the signal interrupts
					p.opens(t, i+1)
				}
			}
			p.exits(t, 1)
			b.wantsAsBefore(t, files, server)
		})
	}
	// Then the .env of the new version, with the secrets, is there already.
	t.Run("at the question", func(t *testing.T) {
		b := newHangupBench(t)
		files := b.files(t)
		p := b.update(t, "~/museion\n")
		p.until(t, "it asked", func() bool { return strings.Contains(p.said(t), "Update it now?") })
		p.signals(t, hangup)
		p.exits(t, 1)
		b.wantsAsBefore(t, files, runsOld)
	})
}

// updateInPipe starts an update whose output goes to a pipe, until readerLeaves.
func (b *hangupBench) updateInPipe(t *testing.T, gates ...string) (p *process, readerLeaves func()) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		_, _ = io.Copy(io.Discard, read)
	}()
	cmd := b.command(t, "~/museion\ny\n", gates...)
	cmd.Stdout, cmd.Stderr = write, write
	p = b.start(t, cmd)
	if err := write.Close(); err != nil { // the process has its own
		t.Fatal(err)
	}
	return p, func() {
		_ = read.Close()
		<-gone
	}
}

// interruptedAt sends the signal while docker is at each of the gates. Only the first one is
// what the signal interrupts: docker goes on at the others.
func (p *process) interruptedAt(t *testing.T, s syscall.Signal, gates int) {
	t.Helper()
	for n := 1; n <= gates; n++ {
		p.waitsAt(t, n)
		p.signals(t, s)
		if n > 1 {
			p.opens(t, n)
		}
	}
}

// As with "2>&1 | tee log", where Ctrl+C or a lost terminal ends tee as well. Neither the update
// nor docker can say anything after that.
func TestUpdateWhoseReaderIsGone(t *testing.T) {
	for name, tc := range map[string]struct {
		signal syscall.Signal
		gates  []string // the signal comes at each of them
		down   bool     // there is no container before
	}{
		"Ctrl+C during the backup":          {syscall.SIGINT, []string{"compose cp *"}, false},
		"a hangup during the backup":        {syscall.SIGHUP, []string{"compose cp *"}, false},
		"SIGTERM during the backup":         {syscall.SIGTERM, []string{"compose cp *"}, false},
		"Ctrl+C while the server stops":     {syscall.SIGINT, []string{"compose stop *"}, false},
		"a hangup, and again at the start":  {syscall.SIGHUP, []string{"compose cp *", "compose up *"}, false},
		"Ctrl+C with a container to remove": {syscall.SIGINT, []string{"compose cp *"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			b := newHangupBench(t)
			if tc.down {
				if err := os.Remove(filepath.Join(b.docker, "server")); err != nil {
					t.Fatal(err)
				}
			}
			files, server := b.files(t), b.server(t)
			p, readerLeaves := b.updateInPipe(t, tc.gates...)
			p.waitsAt(t, 1)
			readerLeaves()
			p.interruptedAt(t, tc.signal, len(tc.gates))
			p.exits(t, 1)
			b.wantsAsBefore(t, files, server)
		})
	}
	// Whoever only stops reading did not stop the update.
	t.Run("without a signal", func(t *testing.T) {
		b := newHangupBench(t)
		p, readerLeaves := b.updateInPipe(t, "compose cp *")
		p.waitsAt(t, 1)
		readerLeaves()
		p.opens(t, 1)
		p.exits(t, 0)
		b.wantsUpdated(t)
	})
}

// wantsAsBefore fails unless nothing of the update is left.
func (b *hangupBench) wantsAsBefore(t *testing.T, files map[string]string, server string) {
	t.Helper()
	if after := b.files(t); !maps.Equal(after, files) {
		t.Errorf("the folder has\n%q\nwant\n%q", after, files)
	}
	if got := b.server(t); got != server {
		t.Errorf("the server is %q, want %q", got, server)
	}
}

// wantsUpdated fails unless the new version runs, with one backup and nothing else left.
func (b *hangupBench) wantsUpdated(t *testing.T) {
	t.Helper()
	if got := b.server(t); got != runsNew {
		t.Errorf("the server is %q, want %q", got, runsNew)
	}
	files := b.files(t)
	b.wantsBackup(t, files)
	maps.DeleteFunc(files, func(name, _ string) bool { return strings.HasPrefix(name, backupsFolder+"/") })
	if names := slices.Sorted(maps.Keys(files)); !slices.Equal(names, []string{".env", "compose.yaml"}) {
		t.Errorf("the folder has %q, want only the files of the installation and the backup", names)
	}
	want, err := composeFiles.ReadFile("compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if files["compose.yaml"] != string(want) || !strings.Contains(files[".env"], "\nMUSEION_VERSION=1.3.0\n") {
		t.Errorf("the files are not those of the new version: %q", files)
	}
}

// wantsBackup returns the name of the only backup, which must have the old database and .env.
func (b *hangupBench) wantsBackup(t *testing.T, files map[string]string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(b.dir, backupsFolder))
	if err != nil || len(entries) != 1 {
		t.Fatalf("the backups are %v, %v; want one", entries, err)
	}
	name := entries[0].Name()
	folder := backupsFolder + "/" + name + "/"
	if !strings.HasPrefix(name, "1.2.3-to-1.3.0-") || strings.HasSuffix(name, ".partial") ||
		!strings.HasPrefix(files[folder+"museion.db"], "SQLite format 3\x00") ||
		!strings.Contains(files[folder+".env"], "\nMUSEION_VERSION=1.2.3\n") {
		t.Errorf("the backup %s is not a whole one of the old version: %q", name, files)
	}
	return name
}

// Then the old server must not run again. The next update finishes this one.
func TestUpdateHangupAfterTheSwitch(t *testing.T) {
	b := newHangupBench(t)
	p := b.update(t, "~/museion\ny\n", "compose up *--wait*")
	p.waitsAt(t, 1)
	p.signals(t, syscall.SIGHUP)
	p.exits(t, 1)

	files := b.files(t)
	backup := b.wantsBackup(t, files)
	if !strings.Contains(files[".env"], "\nMUSEION_VERSION=1.3.0\n") || !strings.Contains(files[updateRecord], backup) {
		t.Errorf(".env is %q and the record %q, want the new version and the backup %s", files[".env"], files[updateRecord], backup)
	}
	if got := b.server(t); got == runsOld {
		t.Error("the old server runs: what users write now is not in the backup")
	}
	for name := range files {
		if strings.HasPrefix(name, ".museion-update") && name != updateRecord {
			t.Errorf("left %s", name)
		}
	}
	if said := p.said(t); !strings.Contains(said, backup) {
		t.Errorf("the output does not name the backup %s:\n%s", backup, said)
	}

	b.update(t, "~/museion\ny\n").exits(t, 0)
	b.wantsUpdated(t)
	if after := b.wantsBackup(t, b.files(t)); after != backup {
		t.Errorf("the backup is now %s, want %s", after, backup)
	}
}

// With nohup, the update goes on without its terminal.
func TestUpdateWithNohup(t *testing.T) {
	b := newHangupBench(t)
	cmd := b.command(t, "~/museion\ny\n", "compose cp *", "compose up *--wait*")
	// What nohup does with the signal, without what it does with the output.
	cmd.Args = append([]string{"sh", "-c", `trap "" HUP; exec "$@"`, "sh", cmd.Path}, cmd.Args[1:]...)
	cmd.Path = "/bin/sh"
	p := b.start(t, cmd)
	for n := range 2 {
		p.waitsAt(t, n+1)
		p.signals(t, syscall.SIGHUP)
		p.opens(t, n+1)
	}
	p.exits(t, 0)
	b.wantsUpdated(t)
}

// Only an update has something to put back: the others end at once, as they always did.
func TestHangupEndsTheOtherCommandsAtOnce(t *testing.T) {
	b := newHangupBench(t)
	files := b.files(t)
	p := b.update(t, "~/museion\ny\n", "pull *")
	p.waitsAt(t, 1)
	p.signals(t, syscall.SIGHUP)
	p.exits(t, 1)
	b.wantsAsBefore(t, files, runsOld)

	hangsUp := func(name string, p *process) {
		t.Helper()
		p.signals(t, syscall.SIGHUP)
		<-p.ended
		if status, ok := p.ProcessState.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGHUP {
			t.Errorf("%s ended with %s, want that SIGHUP ended it; output:\n%s", name, p.ProcessState, p.said(t))
		}
	}
	install := b.command(t, "")
	install.Args[len(install.Args)-1] = "install"
	p = b.start(t, install)
	p.until(t, "it asked", func() bool { return strings.Contains(p.said(t), "Installation folder") })
	hangsUp("install", p)

	// A database that takes the connection and never answers.
	var config net.ListenConfig
	silent, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	_, port, err := net.SplitHostPort(silent.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{"migrate up": {"migrate", "up"}, "the server": nil} {
		cmd := serverCommand(t, "DB_DRIVER=postgres", "DB_HOST=127.0.0.1", "DB_PORT="+port, "DB_NAME=museion", "DB_USER=museion")
		cmd.Args = append(cmd.Args, args...)
		p := startProcess(t, cmd)
		accepted := make(chan net.Conn, 1)
		go func() {
			if conn, err := silent.Accept(); err == nil {
				accepted <- conn
			}
		}()
		p.until(t, name+" connected", func() bool { return len(accepted) > 0 })
		hangsUp(name, p)
		_ = (<-accepted).Close()
	}
}
