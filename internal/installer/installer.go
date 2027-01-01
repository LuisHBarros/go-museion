// Package installer sets up a server on this machine with Docker Compose: it asks for the
// settings in the terminal, writes the compose files and .env, starts the containers,
// registers the first account and picks where the books are stored.
package installer

import (
	"context"
	"errors"
	"io"
	"io/fs"
)

// ErrCancelled means the user left the installer.
var ErrCancelled = errors.New("installation cancelled")

// Options are what the installer gets from the command.
type Options struct {
	// Version is the tag of the image to install.
	Version string
	// Compose has compose.yaml, compose.postgres.yaml, compose.mysql.yaml and
	// compose.rustfs.yaml.
	Compose fs.FS
	// CheckUsername, CheckEmail and CheckPassword return why the server would refuse a value, or nil.
	CheckUsername func(string) error
	CheckEmail    func(string) error
	CheckPassword func(string) error
	// Out is the terminal.
	Out io.Writer
	// CleaningUp, if not nil, is called before an update that failed puts the containers back,
	// which a closed terminal must not interrupt. The update ends after that.
	CleaningUp func()
}

// questions asks the user. Each method starts from the values in the answers, and changes
// them only if it returns nil. They return ErrCancelled if the user leaves. problem says
// why the question is asked again, or is empty.
type questions interface {
	// folder asks for Dir, again if there is a problem.
	folder(ctx context.Context, a *answers, problem string) error
	// settings asks for all the rest, and then to confirm a summary of it.
	settings(ctx context.Context, a *answers) error
	// database asks for DB again.
	database(ctx context.Context, a *answers, problem string) error
	// account asks for Account.
	account(ctx context.Context, a *answers, problem string) error
	// storage asks for S3 again: where the books go. Without object storage, they stay
	// with the other data.
	storage(ctx context.Context, a *answers, problem string) error
	// confirmShowConfig asks whether to show why compose cannot read the files in dir.
	confirmShowConfig(ctx context.Context, dir string) (bool, error)
}

// updateQuestions asks the user about an update. The methods return ErrCancelled if the
// user leaves.
type updateQuestions interface {
	// updateFolder asks for the folder of the installation, starting from dir.
	updateFolder(ctx context.Context, dir *string) error
	// confirmUpdate shows the folder and both versions, and returns nil to go on.
	confirmUpdate(ctx context.Context, dir, from, to string) error
	// confirmBackup returns nil if the user has a backup of their own database server.
	confirmBackup(ctx context.Context) error
	// confirmShowConfig is that of questions.
	confirmShowConfig(ctx context.Context, dir string) (bool, error)
}

// output is what the user sees between the questions.
type output interface {
	title(s string)
	// busy says what is going on until the next step, fail or question.
	busy(s string)
	// step says that something is done.
	step(s string)
	// fail says what went wrong, and what was printed about it.
	fail(problem, detail string)
	// done says how to use the installation. s3Problem, if not empty, says why the
	// object storage could not be set up.
	done(a answers, s3Problem string)
	// docker is where the output of docker goes.
	docker() io.Writer
}

// runner runs docker in dir, with the environment of this process without the variables
// that would replace those of .env.
type runner interface {
	// output returns what docker prints. The error has what it prints on stderr.
	output(ctx context.Context, dir string, args ...string) (string, error)
	// show lets docker print on the terminal.
	show(ctx context.Context, dir string, args ...string) error
	// stream writes what docker prints on stdout to w, and nothing else.
	stream(ctx context.Context, dir string, w io.Writer, args ...string) error
}
