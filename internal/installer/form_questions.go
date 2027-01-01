package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The defaults of the questions.
const (
	defaultDir      = "~/museion"
	defaultDBName   = "museion"
	defaultInterval = "6h"
	noScan          = "0"
)

// The answers to the database question. The others are a driver, for a container.
const (
	existingPostgres = "existing-postgres"
	existingMySQL    = "existing-mysql"
)

// The answers to the summary.
const (
	choiceInstall = "install"
	choiceChange  = "change"
	choiceCancel  = "cancel"
)

func (f *form) folder(ctx context.Context, a *answers, problem string) error {
	f.wizard.begin(stepFolder, problem != "")
	f.problem(problem)
	dir := a.Dir
	if dir == "" {
		dir = defaultDir
	}
	err := f.show(ctx, f.input(question{
		title: "Installation folder",
		help: "The folder that will hold the few files that run the server. " +
			"Its name also names the program in Docker. Press Ctrl+C to leave at any time.",
	}, &dir, func(s string) error {
		if err := required(s); err != nil {
			return err
		}
		return checkDir(expandDir(s))
	}))
	if err != nil {
		return err
	}
	a.Dir = expandDir(dir)
	return nil
}

func (f *form) updateFolder(ctx context.Context, dir *string) error {
	typed := *dir
	if typed == "" {
		typed = defaultDir
	}
	err := f.show(ctx, f.input(question{
		title: "Installation folder",
		help:  "The folder that you gave to museion install. Press Ctrl+C to leave at any time.",
	}, &typed, func(s string) error {
		_, err := folderPath(s)
		return err
	}))
	if err != nil {
		return err
	}
	*dir = expandDir(typed)
	return nil
}

func (f *form) confirmUpdate(ctx context.Context, dir, from, to string) error {
	var wanted bool
	err := f.show(ctx, f.yesNo(question{
		title: "Update it now?",
		help: "The installation in " + dir + " has version " + from + ". The new version is " + to + ". " +
			"Nothing has been changed yet.",
	}, &wanted))
	if err != nil {
		return err
	}
	if !wanted {
		return ErrCancelled
	}
	return nil
}

func (f *form) confirmBackup(ctx context.Context) error {
	var has bool
	err := f.show(ctx, f.yesNo(question{
		title: "Do you have a current backup of the database?",
		help: "The database is on a server that museion install did not start, so this program does not back it up. " +
			"The update can change it, and only a backup brings it back. Nothing has been changed yet.",
	}, &has))
	if err != nil {
		return err
	}
	if !has {
		return ErrCancelled
	}
	return nil
}

func (f *form) confirmShowConfig(ctx context.Context, dir string) (bool, error) {
	// After the folder, with no way back to it.
	f.wizard.begin(stepFolder, true)
	var show bool
	err := f.show(ctx, f.yesNo(question{
		title: "Run docker compose config --quiet to see why?",
		help: "Docker Compose cannot read the files in " + dir + ". Nothing has been changed. " +
			"The command only checks the files, but its message may show a password from .env.",
	}, &show))
	return show, err
}

// settings works on a copy: a changes only if the user chooses to install. The user can
// go back from each screen, and from the summary to any step.
func (f *form) settings(ctx context.Context, a *answers) error {
	c := *a
	setDefaults(&c)
	steps := []func(context.Context, *answers) error{
		f.askDatabase, f.askData, f.askS3, f.askImport, f.askNetwork, f.askAccount,
	}
	// i is len(steps) at the summary.
	for i := 0; ; {
		var err error
		if i < len(steps) {
			f.wizard.begin(stepDatabase+i, false)
			err = steps[i](ctx, &c)
		} else {
			f.wizard.begin(stepReview, false)
			err = f.confirm(ctx, c)
			if err == nil {
				*a = c
				return nil
			}
		}
		if i, err = f.wizard.next(i, err); err != nil {
			return err
		}
	}
}

func setDefaults(a *answers) {
	if a.DB.Driver == "" {
		a.DB.Driver = driverSQLite
	}
	if a.Port == "" {
		a.Port = defaultPort
	}
	if a.ScanInterval == "" {
		a.ScanInterval = noScan
	}
}

// confirm shows the summary and asks what to do with it. It returns nil to install.
func (f *form) confirm(ctx context.Context, a answers) error {
	if f.wizard != nil {
		return f.wizard.review(ctx, a)
	}
	f.print.summary(a)
	choice := choiceInstall
	err := f.show(ctx, f.choose(question{
		title: "Is this right?",
		help:  "Nothing has been written or started yet.",
	}, &choice,
		newOption("Install", choiceInstall),
		newOption("Change the answers", choiceChange),
		newOption("Cancel", choiceCancel),
	))
	switch {
	case err != nil:
		return err
	case choice == choiceChange:
		return &jumpError{step: stepDatabase}
	case choice == choiceCancel:
		return ErrCancelled
	}
	return nil
}

func (f *form) database(ctx context.Context, a *answers, problem string) error {
	c := *a
	setDefaults(&c)
	f.wizard.begin(stepDatabase, true)
	f.problem(problem)
	if err := f.askDatabase(ctx, &c); err != nil {
		return err
	}
	a.DB = c.DB
	return nil
}

func (f *form) account(ctx context.Context, a *answers, problem string) error {
	c := *a
	f.wizard.begin(stepAccount, true)
	f.problem(problem)
	if err := f.askAccount(ctx, &c); err != nil {
		return err
	}
	a.Account = c.Account
	return nil
}

func (f *form) storage(ctx context.Context, a *answers, problem string) error {
	c := *a
	f.wizard.begin(stepBooks, true)
	f.problem(problem)
	if err := f.askS3(ctx, &c); err != nil {
		return err
	}
	a.S3 = c.S3
	return nil
}

// problem says why the next questions are asked again.
func (f *form) problem(problem string) {
	switch {
	case problem == "":
	case f.wizard != nil:
		f.wizard.note = problem
	default:
		f.print.fail(problem, "")
	}
}

func (f *form) askDatabase(ctx context.Context, a *answers) error {
	kind := a.DB.Driver
	if a.DB.External {
		kind = "existing-" + a.DB.Driver
	}
	err := f.show(ctx, f.choose(question{
		title: "Database",
		help:  "Where the list of books and accounts is kept. SQLite is right for most people.",
	}, &kind,
		newOption("SQLite: a single file, nothing to look after (recommended)", driverSQLite),
		newOption("PostgreSQL, started for you next to the server", driverPostgres),
		newOption("MySQL, started for you next to the server", driverMySQL),
		newOption("A PostgreSQL server I already have", existingPostgres),
		newOption("A MySQL server I already have", existingMySQL),
	))
	if err != nil {
		return err
	}
	driver, external := strings.CutPrefix(kind, "existing-")
	if !external {
		a.DB = database{Driver: driver}
		return nil
	}
	return f.askExternal(ctx, a, driver)
}

func dbPort(driver string) string {
	if driver == driverMySQL {
		return "3306"
	}
	return "5432"
}

func (f *form) askExternal(ctx context.Context, a *answers, driver string) error {
	db := a.DB
	// The port of the other kind of server is not a choice the user made.
	if db.Port == "" || db.Driver != driver && db.Port == dbPort(db.Driver) {
		db.Port = dbPort(driver)
	}
	db.Driver, db.External = driver, true
	if db.Host == "" {
		db.Host, db.Name, db.User = "localhost", defaultDBName, defaultDBName
	}
	err := f.show(ctx,
		f.input(question{
			title: "Database server address",
			help: "The name or address of the computer with the database. localhost is this one: " +
				"it must then accept connections from Docker containers, not only on 127.0.0.1.",
		}, &db.Host, checkHost),
		f.input(question{
			title: "Database server port",
			help:  "The number the database listens on. Keep it unless you changed it.",
		}, &db.Port, checkDBPort),
	)
	if err != nil {
		return err
	}
	err = f.show(ctx,
		f.input(question{
			title: "Database name",
			help:  "An empty database that you have made for this server.",
		}, &db.Name, requiredLine),
		f.input(question{
			title: "Database user",
			help:  "The database account that may create tables in it.",
		}, &db.User, requiredLine),
		f.secret(question{
			title: "Database password",
			help:  "The password of that database account. It is not shown.",
		}, &db.Password, plainLine),
	)
	if err != nil {
		return err
	}
	trim(&db.Host, &db.Port, &db.Name, &db.User)
	a.DB = db
	return nil
}

// checkHost refuses a URL: it could carry a password, which the summary would show.
func checkHost(s string) error {
	if strings.ContainsAny(s, "@/ ") {
		return errors.New("give only the name or address, such as db.example.com")
	}
	return requiredLine(s)
}

func requiredLine(s string) error {
	if err := required(s); err != nil {
		return err
	}
	return plainLine(s)
}

// askData asks where the data lives: in a Docker volume or in a folder of this machine.
func (f *form) askData(ctx context.Context, a *answers) error {
	const volume, folder = "volume", "folder"
	place := volume
	if a.DataDir != "" {
		place = folder
	}
	err := f.show(ctx, f.choose(question{
		title: "Where to keep the data",
		help:  "Your books, their covers and the SQLite database.",
	}, &place,
		newOption("Let Docker look after it (a Docker volume)", volume),
		newOption("In a folder that I can open and copy", folder),
	))
	if err != nil {
		return err
	}
	if place == volume {
		a.DataDir = ""
		return nil
	}
	dir := a.DataDir
	if dir == "" {
		dir = filepath.Join(a.Dir, "data")
	}
	err = f.show(ctx, f.input(question{
		title: "Data folder",
		help:  "A new or empty folder on this computer.",
	}, &dir, func(s string) error { return checkDataPath(a.Dir, s) }))
	if err != nil {
		return err
	}
	a.DataDir = expandDir(dir)
	return nil
}

func checkDataPath(installDir, s string) error {
	if err := requiredLine(s); err != nil {
		return err
	}
	if err := checkDataOverlap(s, installDir); err != nil {
		return err
	}
	return checkDataDir(s)
}

func (f *form) askImport(ctx context.Context, a *answers) error {
	wanted := a.ImportDir != ""
	err := f.show(ctx, f.yesNo(question{
		title: "Import books from a folder?",
		help:  "The server can add the books of a folder on this computer. It never changes them.",
	}, &wanted))
	if err != nil {
		return err
	}
	if !wanted {
		a.ImportDir, a.ScanInterval = "", noScan
		return nil
	}
	dir, interval := a.ImportDir, a.ScanInterval
	if dir == "" {
		interval = defaultInterval
	}
	// With a data folder the containers run as this user, unless that is root, see
	// containerUser. Then they read what the user can.
	asUser := a.DataDir != "" && os.Getuid() != 0
	err = f.show(ctx, f.input(question{
		title: "Folder with books",
		help:  "An existing folder, such as ~/Books.",
	}, &dir, func(s string) error {
		if err := requiredLine(s); err != nil {
			return err
		}
		if err := checkImportDir(s, asUser); err != nil {
			return err
		}
		return checkImportOverlap(s, a.DataDir)
	}))
	if err != nil {
		return err
	}
	err = f.show(ctx, f.choose(question{
		title: "Look for new books",
		help:  "How often the server looks in that folder. You can also ask it to in the web app.",
	}, &interval, intervalOptions(interval)...))
	if err != nil {
		return err
	}
	a.ImportDir, a.ScanInterval = expandDir(dir), interval
	return nil
}

func intervalOptions(present string) []option {
	options := []option{
		newOption("Never by itself", noScan),
		newOption("Every hour", "1h"),
		newOption("Every 6 hours", defaultInterval),
		newOption("Once a day", "24h"),
	}
	for _, o := range options {
		if o.Value == present {
			return options
		}
	}
	return append(options, newOption("Every "+present, present))
}

func (f *form) askNetwork(ctx context.Context, a *answers) error {
	port, proxy := a.Port, a.Proxy
	err := f.show(ctx,
		f.input(question{
			title: "Port",
			help:  "The number in the address of the site: http://localhost:8000. Keep it if unsure.",
		}, &port, checkPort),
		f.yesNo(question{
			title: "Is there an HTTPS proxy on this computer?",
			help: "A program that puts the site on the internet safely, over HTTPS. " +
				"Without one, only this computer can open the site.",
		}, &proxy),
	)
	if err != nil {
		return err
	}
	a.Port, a.Proxy = strings.TrimSpace(port), proxy
	return nil
}

func (f *form) askAccount(ctx context.Context, a *answers) error {
	acc := a.Account
	err := f.show(ctx,
		f.input(question{
			title: "Your user name",
			help:  "The first account. It manages the server and the other accounts.",
		}, &acc.Username, f.opts.CheckUsername),
		f.input(question{
			title: "Your email address",
			help:  "It identifies your account.",
		}, &acc.Email, f.opts.CheckEmail),
	)
	if err != nil {
		return err
	}
	trim(&acc.Username, &acc.Email)
	if err := f.askPassword(ctx, &acc.Password); err != nil {
		return err
	}
	a.Account = acc
	return nil
}

// askPassword asks twice. It checks again afterwards: accessible mode goes on when a
// password could not be read.
func (f *form) askPassword(ctx context.Context, password *string) error {
	for range passwordTries {
		first, second := *password, *password
		err := f.show(ctx,
			f.secret(question{
				title: "Password",
				help:  "The password you will sign in with. It is not shown.",
			}, &first, f.opts.CheckPassword),
			f.secret(question{
				title: "Password again",
				help:  "The same once more, in case of a typing mistake.",
			}, &second, func(s string) error {
				if s != first {
					return errors.New("the two passwords are not the same")
				}
				return nil
			}),
		)
		if err != nil {
			return err
		}
		if first == second && f.opts.CheckPassword(first) == nil {
			*password = first
			return nil
		}
	}
	return errNoTerminal
}
