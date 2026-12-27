package installer

import (
	"context"
	"os"
)

// Run installs a server in a folder that the user picks, or continues the installation
// that the folder has.
func Run(ctx context.Context, opts Options) error {
	if ctx.Err() != nil {
		return ErrCancelled
	}
	f := newForm(opts)
	if f.accessible {
		out := newPrinter(opts.Out)
		return newInstaller(opts, f, out).run(ctx)
	}
	// Stdin may be a pipe: the program then reads from the terminal itself.
	if !isTerminal(opts.Out) {
		return errNoTerminal
	}
	return runWizard(ctx, f, opts.Out, func(ctx context.Context, ask questions, out output) error {
		return newInstaller(opts, ask, out).run(ctx)
	})
}

func newInstaller(opts Options, ask questions, out output) *installer {
	return &installer{
		opts:      opts,
		ask:       ask,
		runner:    &terminalRunner{out: out.docker()},
		out:       out,
		newClient: newClient,
		uid:       os.Geteuid(), // as writeFiles sees it
		gid:       os.Getegid(),
		portFree:  checkPort,
	}
}
