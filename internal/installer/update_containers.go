package installer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// container is what docker shows of the container of a service. It is empty for a service
// without one.
type container struct {
	state, image string
	healthy      bool
}

func (c container) exists() bool { return c.state != "" }

// runs is also true for one that docker starts again and again, or that is paused.
func (c container) runs() bool {
	return slices.Contains([]string{"running", "restarting", "paused"}, c.state)
}

// containers are those of the project, by service, without those of compose run. It asks
// docker itself: what compose ps prints is not the same in all versions.
func (d docker) containers(ctx context.Context, project string) (map[string]container, error) {
	out, err := d.run.output(ctx, anyDir, "ps", "-a", "--filter", "label=com.docker.compose.project="+project, "--format",
		`{{.Label "com.docker.compose.service"}}|{{.Label "com.docker.compose.oneoff"}}|{{.State}}|{{.Status}}|{{.Image}}`)
	if err != nil {
		return nil, fmt.Errorf("could not list the containers: %w", err)
	}
	found := map[string]container{}
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimSpace(line), "|", 5)
		if len(f) < 5 {
			return nil, errors.New("could not read the list of containers")
		}
		service, oneOff := f[0], f[1]
		if oneOff == "True" || found[service].runs() {
			continue
		}
		found[service] = container{state: f[2], image: f[4], healthy: strings.HasSuffix(f[3], "(healthy)")}
	}
	return found, nil
}

// startForBackup starts or makes only what a copy of the database needs, as the files of the
// installation say. before are the containers that are there.
func (d docker) startForBackup(ctx context.Context, before map[string]container, kind string) error {
	switch kind {
	case driverSQLite:
		if before["server"].exists() {
			return nil // a copy needs no more, also if it does not run
		}
		return d.run.show(ctx, d.dir, d.compose("up", "--no-start", "--no-deps", "--no-recreate", "server")...)
	case driverPostgres, driverMySQL:
		if db := before["db"]; db.runs() && db.healthy {
			return nil
		}
		return d.run.show(ctx, d.dir, d.compose("up", "-d", "--wait", "--wait-timeout", upWaitSeconds,
			"--no-deps", "--no-recreate", "db")...)
	}
	return nil
}

// putBack undoes what startForBackup did, also after Ctrl+C, and stopServer if stopped is set.
func (in *installer) putBack(ctx context.Context, d docker, before map[string]container, kind string, stopped bool) error {
	if in.opts.CleaningUp != nil {
		in.opts.CleaningUp()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restartTimeout)
	defer cancel()
	var failed error
	// The server comes first: it looks for the database when it starts.
	if stopped {
		failed = in.startAgain(ctx, d)
	} else if !before["server"].exists() && kind == driverSQLite {
		failed = d.removeContainer(ctx, "server")
	}
	if db := before["db"]; kind == driverPostgres || kind == driverMySQL {
		if !db.exists() {
			failed = errors.Join(failed, d.removeContainer(ctx, "db"))
		} else if !db.runs() {
			failed = errors.Join(failed, d.stopDatabase(ctx))
		}
	}
	if failed != nil {
		return leftError{failed}
	}
	return nil
}

// startAgain starts the server that ran before.
func (in *installer) startAgain(ctx context.Context, d docker) error {
	in.out.busy("Starting the old server again")
	// After Ctrl+C docker can still be stopping it, and a start would do nothing. If this
	// fails, the start says enough.
	_ = d.stopServer(ctx)
	// Not compose start: that refuses if the database is not healthy, and the server ran beside
	// it. The container stays the one that it was.
	if err := d.run.show(ctx, d.dir, d.compose("up", "-d", "--no-deps", "--no-recreate", "server")...); err != nil {
		return fmt.Errorf("the old server did not start again: %w; to start it, run \"docker compose up -d\" in %s", err, d.dir)
	}
	in.out.step("Started the old server again")
	return nil
}

func (d docker) stopServer(ctx context.Context) error {
	return d.run.show(ctx, d.dir, d.compose("stop", "server")...)
}

func (d docker) stopDatabase(ctx context.Context) error {
	if err := d.run.show(ctx, d.dir, d.compose("stop", "db")...); err != nil {
		return fmt.Errorf("the database was started for the backup, and could not be stopped again: %w", err)
	}
	return nil
}

// removeContainer removes a container that was made for the backup. Volumes stay.
func (d docker) removeContainer(ctx context.Context, service string) error {
	if err := d.run.show(ctx, d.dir, d.compose("rm", "-s", "-f", service)...); err != nil {
		return fmt.Errorf("the container of %s was made for the backup, and could not be removed again: %w", service, err)
	}
	return nil
}
