package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// backupsDir, in the installation folder, has a folder for each backup. Nothing removes
	// or changes one that is finished.
	backupsDir = "update-backups"
	// partialSuffix ends the name of a backup until all of it is there.
	partialSuffix = ".partial"
	// outsideDir, in a backup, has the compose files from outside the installation folder,
	// with their whole path.
	outsideDir = "outside"

	sqliteBackup = "museion.db"
	dumpBackup   = "museion.sql"

	// imageDir is the working directory of the image, see the Dockerfile.
	imageDir = "/data"

	// restartTimeout is more than the stop_grace_period of the server.
	restartTimeout = 2 * time.Minute

	sqliteHeader = "SQLite format 3\x00"
	// dumpTail is more than what follows the data in a dump.
	dumpTail = 1024
)

// The ends of complete dumps. Each needs its whole line: a book can have the same words, but
// a line break in a value is escaped.
var (
	postgresEnd = regexp.MustCompile(`\n-- PostgreSQL database dump complete\n--\s*(?:\\unrestrict \S+\s*)?$`)
	mysqlEnd    = regexp.MustCompile(`\n-- Dump completed[^\n]*\n\s*$`)
)

// mysqlDump gets the user and the database as $1 and $2. The password is that of the
// container, so it is no argument.
const mysqlDump = `MYSQL_PWD=$MYSQL_PASSWORD mysqldump --no-tablespaces -u "$1" "$2"`

// databaseSettings is what the server knows of its database, without the password.
type databaseSettings struct {
	driver, host, name, user string
	container                bool // there is a service db
}

// kind is the driver of a database that an update can back up, or "" for a server that the
// installer did not start.
func (s databaseSettings) kind() string {
	// The names are those that db.Open takes.
	switch driver := strings.ToLower(strings.TrimSpace(s.driver)); {
	case driver == driverSQLite || driver == "sqlite3":
		return driverSQLite
	case !s.container || s.host != "db":
		return ""
	case driver == driverPostgres || driver == "postgresql":
		return driverPostgres
	case driver == driverMySQL:
		return driverMySQL
	}
	return ""
}

// backUp stops the server and copies its database, and .env and the compose files in files,
// to a new folder, which it returns. The server is then left stopped, but after an error it
// runs again.
func (in *installer) backUp(ctx context.Context, d docker, from string, db databaseSettings, files []string) (folder string, err error) {
	partial, err := makeBackupFolder(d.dir, from, in.opts.Version)
	if err != nil {
		return "", fmt.Errorf("could not create a folder for the backup: %w; nothing was changed", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(partial))
		}
	}()
	in.out.busy("Stopping the server, and backing up")
	folder, err = d.writeBackup(ctx, partial, db, files)
	if err != nil {
		err = fmt.Errorf("could not make the backup: %w; the files of the installation were not changed", err)
		return "", errors.Join(err, in.startAgain(ctx, d))
	}
	in.out.step("The backup is in " + folder)
	return folder, nil
}

// makeBackupFolder makes a folder in dir for a backup that is not finished. Neither it nor
// the one that it becomes was there before.
func makeBackupFolder(dir, from, to string) (partial string, err error) {
	root := filepath.Join(dir, backupsDir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	name := filepath.Join(root, from+"-to-"+to+"-"+time.Now().UTC().Format("20060102T150405Z"))
	for n := 1; ; n++ {
		folder := name
		if n > 1 {
			folder += "-" + strconv.Itoa(n)
		}
		if _, err := os.Lstat(folder); err == nil {
			continue
		}
		err := os.Mkdir(folder+partialSuffix, 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return folder + partialSuffix, err
	}
}

// writeBackup fills the folder partial, and then gives it the name of a finished one.
func (d docker) writeBackup(ctx context.Context, partial string, db databaseSettings, files []string) (folder string, err error) {
	if err := d.stopServer(ctx); err != nil {
		return "", err
	}
	if err := d.backUpDatabase(ctx, partial, db); err != nil {
		return "", err
	}
	if err := backUpFiles(d.dir, partial, files); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	folder = strings.TrimSuffix(partial, partialSuffix)
	return folder, os.Rename(partial, folder)
}

func (d docker) stopServer(ctx context.Context) error {
	return d.run.show(ctx, d.dir, d.compose("stop", "server")...)
}

// startAgain starts the server as it was before backUp, also after Ctrl+C.
func (in *installer) startAgain(ctx context.Context, d docker) error {
	interrupted := ctx.Err() != nil
	in.out.busy("Starting the old server again")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restartTimeout)
	defer cancel()
	// After Ctrl+C docker can still be stopping it, and a start would do nothing. If this
	// fails, the start says enough.
	_ = d.stopServer(ctx)
	if err := d.run.show(ctx, d.dir, d.compose("start", "server")...); err != nil {
		err = fmt.Errorf("the old server did not start again: %w; to start it, run \"docker compose up -d\" in %s", err, d.dir)
		if interrupted { // the update then ends only with ErrCancelled
			in.out.fail("The update was interrupted", err.Error())
		}
		return err
	}
	in.out.step("Started the old server again")
	return nil
}

// backUpDatabase copies the database to folder, unless it is on a server of the owner.
func (d docker) backUpDatabase(ctx context.Context, folder string, db databaseSettings) error {
	switch db.kind() {
	case driverSQLite:
		return d.copySQLite(ctx, folder, db.name)
	case driverPostgres:
		return d.dump(ctx, folder, postgresEnd, "pg_dump", "-U", db.user, db.name)
	case driverMySQL:
		return d.dump(ctx, folder, mysqlEnd, "sh", "-c", mysqlDump, "sh", db.user, db.name)
	}
	return nil
}

// dump writes what the command prints in the container of the database to folder. A dump
// that was cut does not match end.
func (d docker) dump(ctx context.Context, folder string, end *regexp.Regexp, command ...string) error {
	file := filepath.Join(folder, dumpBackup)
	args := d.compose(append([]string{"exec", "-T", "db"}, command...)...)
	err := createFile(file, func(w io.Writer) error { return d.run.stream(ctx, d.dir, w, args...) })
	if err != nil {
		return err
	}
	tail, err := readTail(file, dumpTail)
	if err != nil {
		return err
	}
	if !end.Match(tail) {
		return errors.New("the dump of the database is not complete")
	}
	return nil
}

// copySQLite copies the SQLite file of the server to folder, with what a server that was
// killed left beside it. Without its -journal, the file can have half a change, and without
// its -wal, it misses the last ones. The server uses a journal, but the file can say WAL.
func (d docker) copySQLite(ctx context.Context, folder, name string) error {
	if !path.IsAbs(name) {
		name = path.Join(imageDir, name)
	}
	target := filepath.Join(folder, sqliteBackup)
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		_, err := d.run.output(ctx, d.dir, d.compose("cp", "server:"+name+suffix, target+suffix)...)
		if suffix != "" && isMissing(err) {
			continue // a server that stopped well leaves none
		}
		if err != nil {
			return err
		}
		if err := settle(target + suffix); err != nil {
			return err
		}
	}
	return checkSQLite(target)
}

// isMissing reports whether docker cp failed because the file is not in the container. Only
// its message says that.
func isMissing(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Could not find the file")
}

// settle makes a file that docker copied readable by this user only, and waits until it is
// on the disk.
func settle(file string) (err error) {
	info, err := os.Lstat(file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file, but %s", file, info.Mode())
	}
	if err := os.Chmod(file, 0o600); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_RDWR, 0) // #nosec G304 -- a file of the backup
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return f.Sync()
}

func checkSQLite(file string) (err error) {
	f, err := os.Open(file) // #nosec G304 -- a file of the backup
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	header := make([]byte, len(sqliteHeader))
	if _, err := io.ReadFull(f, header); err != nil || !bytes.Equal(header, []byte(sqliteHeader)) {
		return errors.New("the copy of the database is not a SQLite file")
	}
	return nil
}

// readTail is the end of a file, at most size bytes.
func readTail(file string, size int64) (tail []byte, err error) {
	f, err := os.Open(file) // #nosec G304 -- a file of the backup
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.NewSectionReader(f, max(0, info.Size()-size), size))
}

// backUpFiles copies .env and the compose files in paths to folder, with the paths that they
// have in dir.
func backUpFiles(dir, folder string, paths []string) error {
	var names []string // in the backup
	source := map[string]string{}
	for _, file := range append([]string{filepath.Join(dir, envFile)}, paths...) {
		file = filepath.Clean(file)
		name, err := filepath.Rel(dir, file)
		if err != nil || !filepath.IsLocal(name) {
			name = filepath.Join(outsideDir, file)
		}
		if !slices.Contains(names, name) { // COMPOSE_FILE can list one twice
			names = append(names, name)
			source[name] = file
		}
	}
	for _, name := range names {
		data, err := os.ReadFile(source[name]) // #nosec G304 -- a file that the .env of the user names
		if err != nil {
			return err
		}
		target := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		err = createFile(target, func(w io.Writer) error {
			_, err := w.Write(data)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// createFile makes a file that is not there yet, readable by this user only, with what fill
// writes. It returns once the file is on the disk.
func createFile(file string, fill func(io.Writer) error) (err error) {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // #nosec G304 -- a file of the backup
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := fill(f); err != nil {
		return err
	}
	return f.Sync()
}
