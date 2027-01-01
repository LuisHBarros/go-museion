package installer

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	// The settings of a database in a container. They differ, so that a dump with one in the
	// place of the other fails.
	testDBUser   = "librarian"
	testDBName   = "shelf"
	testDBSecret = "DBPASSWORD234567" // that of bench.existing

	// The ends of dumps. PostgreSQL 18 writes \unrestrict after the line that says so.
	testPostgresEnd = "--\n-- PostgreSQL database dump complete\n--\n\n\\unrestrict k3y\n\n"
	testMySQLEnd    = "-- Dump completed on 2026-12-31  9:00:00\n"

	testPostgresDump = "--\n-- PostgreSQL database dump\n--\n\n\\restrict k3y\n\n" +
		"COPY public.books (id, title) FROM stdin;\n1\tDom Casmurro\n\\.\n\n" + testPostgresEnd
	testMySQLDump = "-- MySQL dump 10.13  Distrib 8.4.1, for Linux (x86_64)\n\n" +
		"INSERT INTO `books` VALUES (1,'Dom Casmurro');\n\n" + testMySQLEnd

	testBookSize = 64 << 10
)

// archive is compose cp to stdout: a tar with the folder, and with all that is in it.
func (c *fakeContainers) archive(w io.Writer, call composeCommand) error {
	_, paths, err := composeArguments(call)
	if err != nil {
		return err
	}
	if len(paths) != 2 || paths[1] != "-" {
		return errors.New("this compose writes one path to stdout")
	}
	source, err := c.from(paths[0])
	if err != nil {
		return err
	}
	entries := c.entries()
	if _, ok := entries[source]; !ok {
		return errNoFile(source)
	}
	out := tar.NewWriter(w)
	if err := writeEntry(out, path.Base(source), entries[source]); err != nil {
		return err
	}
	if c.onArchive != nil {
		if err := c.onArchive(); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if !strings.HasPrefix(name, source+"/") {
			continue
		}
		if err := writeEntry(out, strings.TrimPrefix(name, path.Dir(source)), entries[name]); err != nil {
			return err
		}
	}
	return errors.Join(c.archiveBooks(out), out.Close())
}

// archiveBooks writes the books of c.books, which are no entries.
func (c *fakeContainers) archiveBooks(out *tar.Writer) error {
	for n := range c.books {
		book := tarEntry{kind: tar.TypeReg, content: strings.Repeat("a", testBookSize)}
		if err := writeEntry(out, fmt.Sprintf("data/books/%d.epub", n), book); err != nil {
			return err
		}
	}
	c.readAll = c.books > 0
	return nil
}

type tarEntry struct {
	kind    byte
	content string
}

// entries are the files of the server, with their folders, by their path.
func (c *fakeContainers) entries() map[string]tarEntry {
	entries := map[string]tarEntry{"/data": {kind: tar.TypeDir}}
	add := func(name string, entry tarEntry) {
		entries[name] = entry
		for dir := path.Dir(name); dir != "/"; dir = path.Dir(dir) {
			entries[dir] = tarEntry{kind: tar.TypeDir}
		}
	}
	for _, name := range c.folders {
		add(name, tarEntry{kind: tar.TypeDir})
	}
	for _, name := range c.links {
		add(name, tarEntry{kind: tar.TypeSymlink})
	}
	for name, content := range c.data {
		add(name, tarEntry{kind: tar.TypeReg, content: content})
	}
	return entries
}

func writeEntry(out *tar.Writer, name string, entry tarEntry) error {
	header := &tar.Header{Typeflag: entry.kind, Name: strings.TrimPrefix(name, "/"), Mode: 0o644, Size: int64(len(entry.content))}
	switch entry.kind {
	case tar.TypeDir:
		header.Name += "/"
	case tar.TypeSymlink:
		header.Linkname = "/library"
	}
	if err := out.WriteHeader(header); err != nil {
		return err
	}
	_, err := io.WriteString(out, entry.content)
	return err
}

// dumpTools makes a folder with a pg_dump and a mysqldump that print what they get, a line
// for each: their name, the password in the environment and the arguments.
func dumpTools(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	const script = "#!/bin/sh\nprintf '%s\\n' \"${0##*/}\" \"$MYSQL_PWD\" \"$@\"\n"
	for _, name := range []string{"pg_dump", "mysqldump"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// dump runs pg_dump or mysqldump in the container of the database.
func (c *fakeContainers) dump(w io.Writer, args []string) error {
	at := slices.Index(args, "db")
	if at < 0 || !c.runs("db") {
		return errors.New(`service "db" is not running`)
	}
	if !hasFlag(args[:at], "-T", "--no-TTY") {
		return errors.New("the input device is not a TTY")
	}
	if c.ours["db"].health != "healthy" {
		return errors.New("the database system is starting up")
	}
	dump, err := c.dumpOf(args[at+1:])
	if err != nil {
		return err
	}
	c.backsUp("a dump")
	if c.onDump != nil {
		return c.onDump(w)
	}
	_, err = io.WriteString(w, dump)
	return err
}

// dumpOf runs the command with the tools of dumpTools and the environment of the container,
// and returns the dump that the real ones would write. They take only the right user,
// database and password.
func (c *fakeContainers) dumpOf(command []string) (dump string, err error) {
	cmd := exec.CommandContext(context.Background(), "env", command...)
	cmd.Env = []string{
		"PATH=" + c.tools + string(os.PathListSeparator) + os.Getenv("PATH"),
		"POSTGRES_USER=" + testDBUser, "POSTGRES_DB=" + testDBName, "POSTGRES_PASSWORD=" + testDBSecret,
		"MYSQL_USER=" + testDBUser, "MYSQL_DATABASE=" + testDBName, "MYSQL_PASSWORD=" + testDBSecret,
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("the dump did not run: %w", err)
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(got) < 2 {
		return "", fmt.Errorf("%q makes no dump", command)
	}
	tool, password := got[0], got[1]
	user, names, flags := dumpArguments(got[2:])
	if user != testDBUser || !slices.Equal(names, []string{testDBName}) {
		return "", fmt.Errorf("%s: access denied for the user %q to the databases %q", tool, user, names)
	}
	if tool == "pg_dump" {
		return testPostgresDump, nil
	}
	// The user of the server has a password, and not the right to read tablespaces.
	if password != testDBSecret || !slices.Contains(flags, "--no-tablespaces") {
		return "", fmt.Errorf("mysqldump: access denied with the flags %q, and the right password: %v", flags, password == testDBSecret)
	}
	return testMySQLDump, nil
}

// dumpArguments reads the arguments of pg_dump or mysqldump.
func dumpArguments(args []string) (user string, names, flags []string) {
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		name, value, inline := strings.Cut(arg, "=")
		isUser := slices.Contains([]string{"-U", "-u", "--user", "--username"}, name)
		switch {
		case !strings.HasPrefix(arg, "-"):
			names = append(names, arg)
		case !isUser:
			flags = append(flags, arg)
		case inline:
			user = value
		case len(args) > 0:
			user, args = args[0], args[1:]
		}
	}
	return user, names, flags
}
