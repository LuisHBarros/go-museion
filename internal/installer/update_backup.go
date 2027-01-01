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
// to the folder partial. Once all is there, that gets its final name, folder, and after an
// error it is removed. runs is whether there is a server to stop.
func (in *installer) backUp(
	ctx context.Context, d docker, partial string, runs bool, run updateRun, files []string,
) (folder string, err error) {
	defer func() {
		if err != nil {
			err = errors.Join(fmt.Errorf("could not make the backup: %w; %s", err, filesUnchanged),
				os.RemoveAll(partial))
		}
	}()
	in.out.busy("Backing up, with the server stopped")
	if runs {
		if err := d.stopServer(ctx); err != nil {
			return "", err
		}
	}
	db := run.current.database
	found, err := d.backUpDatabase(ctx, partial, db)
	if err != nil {
		return "", err
	}
	if !found && db.kind() != "" {
		in.out.step("There is no database yet, so the backup has only " + envFile + " and the compose files")
	}
	// The record of this update takes the place of the one before, whose backup is then only
	// named here.
	if len(run.unfinished) > 0 {
		if err := writeUpdateState(partial, run.unfinished[0]); err != nil {
			return "", err
		}
	}
	if folder, err = finishBackup(ctx, d.dir, partial, files); err != nil {
		return "", err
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

// finishBackup copies the files to the folder partial, which has the database, and then gives
// it the name of a finished one.
func finishBackup(ctx context.Context, dir, partial string, files []string) (folder string, err error) {
	if err := backUpFiles(dir, partial, files); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	folder = strings.TrimSuffix(partial, partialSuffix)
	return folder, os.Rename(partial, folder)
}

// backUpDatabase copies the database to folder. found is false if it is on a server of the
// owner, or if there is none yet.
func (d docker) backUpDatabase(ctx context.Context, folder string, db databaseSettings) (found bool, err error) {
	switch db.kind() {
	case driverSQLite:
		return d.copySQLite(ctx, folder, db.name)
	case driverPostgres:
		return true, d.dump(ctx, folder, postgresEnd, "pg_dump", "-U", db.user, db.name)
	case driverMySQL:
		return true, d.dump(ctx, folder, mysqlEnd, "sh", "-c", mysqlDump, "sh", db.user, db.name)
	}
	return false, nil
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
// found is false if the server has nothing yet.
func (d docker) copySQLite(ctx context.Context, folder, name string) (found bool, err error) {
	if !path.IsAbs(name) {
		name = path.Join(imageDir, name)
	}
	target := filepath.Join(folder, sqliteBackup)
	size, err := d.copyOut(ctx, name, target)
	if err != nil {
		return false, err
	}
	if size == 0 {
		if err := d.checkNoData(ctx, name); err != nil {
			return false, err
		}
		return false, removeFiles(folder, sqliteBackup)
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} { // a server that stopped well leaves none
		if _, err := d.copyOut(ctx, name+suffix, target+suffix); err != nil {
			return false, err
		}
	}
	return true, checkSQLite(target)
}

// copyOut copies a file of the server to target, and returns its size, which is 0 too if the
// file is not there.
func (d docker) copyOut(ctx context.Context, name, target string) (size int64, err error) {
	_, err = d.run.output(ctx, d.dir, d.compose("cp", "server:"+name, target)...)
	if isMissing(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := settle(target); err != nil {
		return 0, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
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
