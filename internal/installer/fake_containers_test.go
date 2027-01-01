package installer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	testSQLitePath = "/data/museion.db"
	testSQLite     = "SQLite format 3\x00 Dom Casmurro"

	// The states of docker ps.
	stateRunning = "running"
	stateExited  = "exited"
	stateCreated = "created"
)

// fakeContainer is a container as docker ps shows it.
type fakeContainer struct {
	project, service, image, state string
	health                         string // healthy, unhealthy or starting
	oneOff                         bool   // of compose run
}

// fakeContainers are the containers of this machine, and what they have.
type fakeContainers struct {
	project string                    // of the installation
	ours    map[string]*fakeContainer // those of the installation, by service
	others  []fakeContainer           // of other projects, or of compose run
	sick    []string                  // the services that do not get healthy
	began   []string                  // what docker was told to start: the services with their images

	data     map[string]string // the files of the server, by their path in the container
	folders  []string          // its folders without a file, besides /data
	links    []string          // its symbolic links
	books    int               // how many more books it has
	readAll  bool              // whether all of those were read
	backedUp []string          // what was copied or dumped
	hot      []string          // those of backedUp that the server could still write to
	tools    string            // the folder with pg_dump and mysqldump

	// during, if set, is called at each copy and dump. The others, if set, say how a command
	// ends; onDump also writes the dump.
	during    func()
	onList    func() error
	onStop    func() error
	onMake    func(service string) error
	onStart   func(service string) error
	onCopy    func(path string) error
	onArchive func() error
	onDump    func(w io.Writer) error
}

func newFakeContainers(t *testing.T) fakeContainers {
	t.Helper()
	return fakeContainers{
		data: map[string]string{testSQLitePath: testSQLite}, tools: dumpTools(t),
		// The server of somebody else says nothing about that of the installation.
		others: []fakeContainer{
			{project: "another", service: "server", image: testNewImage, state: stateRunning, health: "healthy"},
			{project: "another", service: "db", image: oldImages.postgres, state: stateRunning, health: "healthy"},
		},
	}
}

// endsByItself reports whether the container of a service only does something at the start.
func endsByItself(service string) bool { return service == "migrate" || service == "bucket" }

// runAll makes the containers of the project, as up does.
func (c *fakeContainers) runAll(project fakeProject) {
	c.project, c.ours = project.Name, map[string]*fakeContainer{}
	for name, service := range project.Services {
		c.ours[name] = &fakeContainer{image: service.Image, state: stateRunning, health: "healthy"}
		if endsByItself(name) {
			c.ours[name].state = stateExited
		}
	}
}

func (c *fakeContainers) runs(service string) bool {
	container := c.ours[service]
	return container != nil && container.state == stateRunning
}

// image is that of the container of a service, or "" without one.
func (c *fakeContainers) image(service string) string {
	if container := c.ours[service]; container != nil {
		return container.image
	}
	return ""
}

// states says of each container whether it runs, and its image. One that never ran is as
// stopped as one that ended.
func (c *fakeContainers) states() map[string]string {
	states := map[string]string{}
	for name, container := range c.ours {
		states[name] = "stopped " + container.image
		if container.state == stateRunning {
			states[name] = "running " + container.image
		}
	}
	return states
}

func (c *fakeContainers) runContainers(dir string, call composeCommand) error {
	flags, names, err := composeArguments(call)
	if err != nil {
		return err
	}
	switch call.command {
	case "stop":
		return c.stop(names)
	case "start":
		return c.start(names)
	case "up":
		return c.up(call, flags, names)
	case "rm":
		return c.remove(flags, names)
	case "cp":
		return c.copy(dir, names)
	case "exec":
		return errors.New("a dump can be larger than the memory: stream it")
	case "ps":
		return errors.New("what compose ps prints is not the same in all versions: ask docker ps")
	}
	return nil
}

var (
	// composeFlags are flags of compose 2.17.0, by the command.
	composeFlags = map[string][]string{
		"start": nil,
		"stop":  {"-t", "--timeout"},
		"rm":    {"-f", "--force", "-s", "--stop", "-v", "--volumes"},
		"cp":    {"-a", "--archive", "-L", "--follow-link", "--index"},
		"up": {
			"-d", "--detach", "--wait", "--wait-timeout", "--no-start", "--no-deps", "--no-recreate", "--force-recreate",
			"--remove-orphans", "--no-build", "--quiet-pull", "--pull", "-t", "--timeout",
		},
	}
	// valueFlags are those of them with a value.
	valueFlags = []string{"-t", "--timeout", "--wait-timeout", "--pull", "--index"}
)

// composeArguments are the flags of a command, without their values, and the other arguments.
func composeArguments(call composeCommand) (flags, names []string, err error) {
	known, ok := composeFlags[call.command]
	if !ok {
		return nil, nil, nil
	}
	isValue := false
	for _, arg := range call.args {
		name, _, inline := strings.Cut(arg, "=")
		switch {
		case isValue:
			isValue = false
		case arg == "-" || !strings.HasPrefix(arg, "-"):
			names = append(names, arg)
		case !slices.Contains(known, name):
			return nil, nil, errors.New("unknown flag: " + name)
		default:
			flags = append(flags, name)
			isValue = !inline && slices.Contains(valueFlags, name)
		}
	}
	return flags, names, nil
}

func hasFlag(flags []string, names ...string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return slices.Contains(flags, name) })
}

// stop stops the services also if onStop then fails: nobody knows how far docker came.
func (c *fakeContainers) stop(names []string) error {
	for name, container := range c.ours {
		if container.state == stateRunning && (len(names) == 0 || slices.Contains(names, name)) {
			container.state = stateExited
		}
	}
	if c.onStop != nil {
		return c.onStop()
	}
	return nil
}

// start runs the containers as they were made: another version in .env changes nothing. It
// waits for the database that a service depends on, and has no flag against that.
func (c *fakeContainers) start(names []string) error {
	for _, name := range names {
		if c.ours[name] == nil {
			return fmt.Errorf("service %q has no container to start", name)
		}
		if db := c.ours["db"]; isNeeded("db", []string{name}) && db != nil && db.state == stateRunning && db.health == "unhealthy" {
			return errors.New("dependency failed to start: container museion-db-1 is unhealthy")
		}
		if err := c.begin(name, false); err != nil {
			return err
		}
	}
	return nil
}

// up makes the services that are not there, or have another image than the files name, and
// starts them.
func (c *fakeContainers) up(call composeCommand, flags, names []string) error {
	if !hasFlag(flags, "-d", "--detach", "--wait", "--no-start") {
		return errors.New("up without -d never ends")
	}
	project, err := call.project()
	if err != nil {
		return err
	}
	order, err := project.order(names, hasFlag(flags, "--no-deps"))
	if err != nil {
		return err
	}
	for _, name := range order {
		if err := c.upOne(name, project.Services[name].Image, flags); err != nil {
			return err
		}
	}
	return nil
}

func (c *fakeContainers) upOne(name, image string, flags []string) error {
	old := c.ours[name]
	if old == nil || hasFlag(flags, "--force-recreate") || old.image != image && !hasFlag(flags, "--no-recreate") {
		if c.onMake != nil {
			if err := c.onMake(name); err != nil {
				return err
			}
		}
		c.ours[name] = &fakeContainer{image: image, state: stateCreated}
	}
	if hasFlag(flags, "--no-start") {
		return nil
	}
	return c.begin(name, hasFlag(flags, "--wait"))
}

// serviceOrder has the services that others depend on, before those.
var serviceOrder = []string{"db", "rustfs", "bucket", "migrate"}

// order has the services in names, or all of them, each after those that it depends on. If
// alone is set, it has only those in names.
func (p fakeProject) order(names []string, alone bool) (order []string, err error) {
	for _, name := range names {
		if _, ok := p.Services[name]; !ok {
			return nil, errors.New("no such service: " + name)
		}
	}
	for name := range p.Services {
		if len(names) == 0 || slices.Contains(names, name) || !alone && isNeeded(name, names) {
			order = append(order, name)
		}
	}
	slices.SortFunc(order, func(a, b string) int { return serviceRank(a) - serviceRank(b) })
	return order, nil
}

// isNeeded reports whether one of the services in names depends on name.
func isNeeded(name string, names []string) bool {
	return slices.Contains(names, "server") && (name == "migrate" || name == "db") ||
		slices.Contains(names, "migrate") && name == "db"
}

func serviceRank(name string) int {
	if name == "server" {
		return len(serviceOrder) + 1
	}
	if at := slices.Index(serviceOrder, name); at >= 0 {
		return at
	}
	return len(serviceOrder)
}

// begin starts a container if it does not run. If wait is set, it ends once it is healthy.
func (c *fakeContainers) begin(name string, wait bool) error {
	container := c.ours[name]
	if container.state != stateRunning {
		c.began = append(c.began, name+" "+container.image)
		if c.onStart != nil {
			if err := c.onStart(name); err != nil {
				return err
			}
		}
		container.state, container.health = stateRunning, "starting"
	}
	switch {
	case endsByItself(name):
		container.state = stateExited
	case !wait:
	case slices.Contains(c.sick, name):
		container.health = "unhealthy"
		return errors.New("container museion-" + name + "-1 is unhealthy")
	default:
		container.health = "healthy"
	}
	return nil
}

// remove removes containers.
func (c *fakeContainers) remove(flags, names []string) error {
	if !hasFlag(flags, "-f", "--force") {
		return errors.New("rm asks first, and nobody can answer")
	}
	for name, container := range c.ours {
		if len(names) > 0 && !slices.Contains(names, name) {
			continue
		}
		if container.state != stateRunning || hasFlag(flags, "-s", "--stop") {
			delete(c.ours, name)
		}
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

// from is the path in the source of compose cp, which must be a container of museion.
func (c *fakeContainers) from(source string) (string, error) {
	service, inContainer, _ := strings.Cut(source, ":")
	if !slices.Contains(museionServices, service) || c.ours[service] == nil {
		return "", fmt.Errorf("no container found for service %q", service)
	}
	return path.Clean(inContainer), nil
}

func errNoFile(name string) error {
	return errors.New("exit status 1: Error response from daemon: Could not find the file " + name + " in container 3f2a")
}

// copy is compose cp from a container to this machine. The copy has the mode that the file
// has in the container.
func (c *fakeContainers) copy(dir string, paths []string) error {
	if len(paths) != 2 || paths[1] == "-" {
		return errors.New("this compose copies one file to a path, and a library can be larger than the memory: stream it")
	}
	source, err := c.from(paths[0])
	if err != nil {
		return err
	}
	c.backsUp(source)
	if c.onCopy != nil {
		if err := c.onCopy(source); err != nil {
			return err
		}
	}
	content, ok := c.data[source]
	if !ok {
		return errNoFile(source)
	}
	target := paths[1]
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		target = filepath.Join(target, filepath.Base(source))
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
		switch call.command {
		case "exec":
			return c.dump(w, call.args)
		case "cp":
			return c.archive(w, call)
		}
	}
	out, err := c.docker(dir, args)
	_, writeErr := io.WriteString(w, out)
	return errors.Join(err, writeErr)
}
