package installer

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	testSQLitePath = "/data/museion.db"
	testSQLite     = "SQLite format 3\x00 Dom Casmurro"

	// The ends of dumps. PostgreSQL 18 writes \unrestrict after the line that says so.
	testPostgresEnd = "--\n-- PostgreSQL database dump complete\n--\n\n\\unrestrict k3y\n\n"
	testMySQLEnd    = "-- Dump completed on 2026-12-31  9:00:00\n"

	testPostgresDump = "--\n-- PostgreSQL database dump\n--\n\n\\restrict k3y\n\n" +
		"COPY public.books (id, title) FROM stdin;\n1\tDom Casmurro\n\\.\n\n" + testPostgresEnd
	testMySQLDump = "-- MySQL dump 10.13  Distrib 8.4.1, for Linux (x86_64)\n\n" +
		"INSERT INTO `books` VALUES (1,'Dom Casmurro');\n\n" + testMySQLEnd
)

// fakeContainers are the containers of an installation, which all run at first.
type fakeContainers struct {
	image    string            // of the container of the server
	stopped  []string          // the services that do not run
	data     map[string]string // the files of the server, by their path in the container
	backedUp []string          // what was copied or dumped
	hot      []string          // those of backedUp that the server could still write to
	// during, if set, is called at each copy and dump. The others, if set, say how a command
	// ends; onDump also writes the dump.
	during  func()
	onStop  func() error
	onStart func() error
	onCopy  func(path string) error
	onDump  func(w io.Writer) error
}

func newFakeContainers(version string) fakeContainers {
	return fakeContainers{image: testImage + ":" + version, data: map[string]string{testSQLitePath: testSQLite}}
}

func (c *fakeContainers) runs(service string) bool { return !slices.Contains(c.stopped, service) }

func (c *fakeContainers) runContainers(dir string, call composeCommand) error {
	switch call.command {
	case "stop":
		return c.stop(serviceNames(call.args))
	case "start":
		return c.start(serviceNames(call.args))
	case "up":
		return c.up(call)
	case "cp":
		return c.copy(dir, call.args)
	case "exec":
		return errors.New("a dump can be larger than the memory: stream it")
	}
	return nil
}

// serviceNames are the services that the arguments of a command name.
func serviceNames(args []string) (names []string) {
	for i, arg := range args {
		isValue := i > 0 && slices.Contains([]string{"-t", "--timeout", "--wait-timeout"}, args[i-1])
		if !isValue && !strings.HasPrefix(arg, "-") {
			names = append(names, arg)
		}
	}
	return names
}

// stop stops the services also if onStop then fails: nobody knows how far docker came.
func (c *fakeContainers) stop(names []string) error {
	if len(names) == 0 {
		names = []string{"server", "db", "rustfs"}
	}
	c.stopped = append(c.stopped, names...)
	if c.onStop != nil {
		return c.onStop()
	}
	return nil
}

// start runs the containers as they were made: another version in .env changes nothing.
func (c *fakeContainers) start(names []string) error {
	if c.onStart != nil {
		if err := c.onStart(); err != nil {
			return err
		}
	}
	c.stopped = slices.DeleteFunc(c.stopped, func(service string) bool {
		return len(names) == 0 || slices.Contains(names, service)
	})
	return nil
}

// up makes the server again, with the image that the files name.
func (c *fakeContainers) up(call composeCommand) error {
	project, err := call.project()
	if err != nil {
		return err
	}
	names := serviceNames(call.args)
	if err := c.start(names); err != nil {
		return err
	}
	if len(names) == 0 || slices.Contains(names, "server") {
		c.image = project.Services["server"].Image
	}
	return nil
}

func (c *fakeContainers) backsUp(what string) {
	c.backedUp = append(c.backedUp, what)
	if c.runs("server") {
		c.hot = append(c.hot, what)
	}
	if c.during != nil {
		c.during()
	}
}

// copy is compose cp from a container to this machine. The copy has the mode that the file
// has in the container.
func (c *fakeContainers) copy(dir string, args []string) error {
	paths := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return strings.HasPrefix(arg, "-") })
	if len(paths) != 2 {
		return errors.New("this compose copies one file to a path")
	}
	service, path, _ := strings.Cut(paths[0], ":")
	if !slices.Contains(museionServices, service) {
		return errors.New("no container found for service " + service)
	}
	c.backsUp(path)
	if c.onCopy != nil {
		if err := c.onCopy(path); err != nil {
			return err
		}
	}
	content, ok := c.data[path]
	if !ok {
		return errors.New("exit status 1: Error response from daemon: Could not find the file " + path + " in container 3f2a")
	}
	target := paths[1]
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		target = filepath.Join(target, filepath.Base(path))
	}
	return errors.Join(os.WriteFile(target, []byte(content), 0o600), os.Chmod(target, 0o644))
}

// stream answers a docker command whose output goes to w.
func (c *fakeCompose) stream(dir string, w io.Writer, args []string) error {
	if args[0] == "compose" {
		call, err := parseCompose(dir, args[1:])
		if err != nil {
			return err
		}
		if call.command == "exec" {
			return c.dump(w, call.args)
		}
	}
	out, err := c.docker(dir, args)
	_, writeErr := io.WriteString(w, out)
	return errors.Join(err, writeErr)
}

// dump runs pg_dump or mysqldump in the container of the database.
func (c *fakeContainers) dump(w io.Writer, args []string) error {
	at := slices.Index(args, "db")
	if at < 0 || !c.runs("db") {
		return errors.New(`service "db" is not running`)
	}
	if flags := args[:at]; !slices.Contains(flags, "-T") && !slices.Contains(flags, "--no-TTY") {
		return errors.New("the input device is not a TTY")
	}
	command := strings.Join(args[at+1:], " ")
	dump, needs := testPostgresDump, []string{"pg_dump", "-U"}
	if strings.Contains(command, "mysqldump") {
		// The user of the server has a password, and not the right to read tablespaces.
		dump, needs = testMySQLDump, []string{"MYSQL_PWD", "--no-tablespaces"}
	}
	for _, need := range needs {
		if !strings.Contains(command, need) {
			return errors.New("the dump needs " + need + ": " + command)
		}
	}
	c.backsUp("a dump")
	if c.onDump != nil {
		return c.onDump(w)
	}
	_, err := io.WriteString(w, dump)
	return err
}
