package migrate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"

	"go-museion/internal/platform/db"
)

// Usage is what the arguments of Run can be.
const Usage = "up | down [N] | status"

// ErrUsage means the arguments of Run are wrong.
var ErrUsage = errors.New("usage: migrate " + Usage)

// Run connects to the database and executes a command: "up", "down [N]" or "status".
// It returns ErrUsage, before connecting, for any other.
func Run(ctx context.Context, opts db.Options, files fs.FS, out io.Writer, args []string) (err error) {
	command, err := parse(args)
	if err != nil {
		return err
	}
	opts.MultiStatements = true // migration files hold several statements
	conn, dialect, err := db.Open(ctx, opts)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close database: %w", closeErr))
		}
	}()
	m, err := New(conn, dialect, files, out)
	if err != nil {
		return err
	}
	return command(ctx, m)
}

func parse(args []string) (func(context.Context, *Migrator) error, error) {
	if len(args) == 0 {
		return nil, ErrUsage
	}
	switch name, args := args[0], args[1:]; {
	case name == "up" && len(args) == 0:
		return func(ctx context.Context, m *Migrator) error { return m.Up(ctx) }, nil
	case name == "status" && len(args) == 0:
		return func(ctx context.Context, m *Migrator) error { return m.Status(ctx) }, nil
	case name == "down" && len(args) <= 1:
		steps := 1
		if len(args) == 1 {
			var err error
			if steps, err = strconv.Atoi(args[0]); err != nil || steps < 1 {
				return nil, errors.New("down: N must be a positive number")
			}
		}
		return func(ctx context.Context, m *Migrator) error { return m.Down(ctx, steps) }, nil
	default:
		return nil, ErrUsage
	}
}
