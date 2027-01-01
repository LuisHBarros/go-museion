package installer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// stopDelay is how long a cancelled docker has to stop before it is killed.
	stopDelay = 15 * time.Second
	// upWaitSeconds is how long `up` waits for healthy containers. MySQL has a
	// start_period of 120s, and the migrations run after it.
	upWaitSeconds = "300"
	// anyDir is where docker runs for what does not concern the installation folder,
	// which may not exist yet. It has no .env nor compose.yaml of someone else.
	anyDir = "/"
)

// composeVariables are the variables that the compose files take from the environment,
// which would win over those of .env. A name that ends in _ stands for all that start
// with it. TestEnvironHasNoComposeVariable fails if a compose file gets one that is not
// here.
var composeVariables = []string{
	"AWS_", "COMPOSE_", "DB_", "MUSEION_", "UPLOAD_",
	"CORS_ORIGINS", "LIBRARY_MAX_GB", "LIBRARY_PATHS", "LOG_FORMAT", "LOG_LEVEL",
	"METRICS_ADDR", "MIN_FREE_DISK_MB", "SCAN_INTERVAL", "SETUP_TOKEN", "TRUSTED_PROXIES",
}

func isComposeVariable(name string) bool {
	return slices.ContainsFunc(composeVariables, func(v string) bool {
		return name == v || strings.HasSuffix(v, "_") && strings.HasPrefix(name, v)
	})
}

// environ is env without the variables of the compose files, and with PWD set to dir.
// Compose names the project after PWD: a stale one would give another name to a folder
// that is a symbolic link.
func environ(env []string, dir string) []string {
	kept := make([]string, 0, len(env)+1)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name != "PWD" && !isComposeVariable(name) {
			kept = append(kept, entry)
		}
	}
	return append(kept, "PWD="+dir)
}

// terminalRunner is the runner that runs the real docker.
type terminalRunner struct{ out io.Writer }

func (terminalRunner) command(ctx context.Context, dir string, args []string) *exec.Cmd {
	// The arguments are those of this package, or paths and names of the user that no shell reads.
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // see above
	cmd.Dir = dir
	cmd.Env = environ(os.Environ(), dir)
	// An interrupt lets compose stop cleanly; WaitDelay kills it if it does not.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = stopDelay
	return cmd
}

func (t terminalRunner) output(ctx context.Context, dir string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := t.command(ctx, dir, args)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := run(ctx, cmd); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// show passes a terminal straight on, so that docker sees it itself. Anything else can be a pipe
// that nobody reads any more, which would end docker at its next line.
func (t terminalRunner) show(ctx context.Context, dir string, args ...string) error {
	cmd := t.command(ctx, dir, args)
	out := t.out
	if !isTerminal(out) {
		out = patientWriter{out}
	}
	cmd.Stdout, cmd.Stderr = out, out
	return run(ctx, cmd)
}

// patientWriter takes all that is written to it, also when out does not any more.
type patientWriter struct{ out io.Writer }

func (w patientWriter) Write(p []byte) (int, error) {
	_, _ = w.out.Write(p)
	return len(p), nil
}

func (t terminalRunner) stream(ctx context.Context, dir string, w io.Writer, args ...string) error {
	var stderr bytes.Buffer
	cmd := t.command(ctx, dir, args)
	cmd.Stdout, cmd.Stderr = w, &stderr
	if err := run(ctx, cmd); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// run reports a cancelled context as such, not as the way docker ended.
func run(ctx context.Context, cmd *exec.Cmd) error {
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("docker %s: %w", strings.Join(cmd.Args[1:], " "), err)
	}
	return nil
}

// docker does what the installer needs of docker, for the installation in dir.
type docker struct {
	run runner
	dir string
	// files are the flags of compose that name other files than those of the installation.
	files []string
}

// compose has the arguments of docker for a command of compose that reads d.files.
func (d docker) compose(args ...string) []string {
	return slices.Concat([]string{"compose"}, d.files, args)
}

func (d docker) check(ctx context.Context) error {
	if _, err := d.run.output(ctx, anyDir, "version", "--format", "{{.Server.Version}}"); err != nil {
		return daemonProblem(err)
	}
	if _, err := d.run.output(ctx, anyDir, "compose", "version", "--short"); err != nil {
		return fmt.Errorf("docker compose is missing; install the Compose plugin"+
			" (https://docs.docker.com/compose/install/) and run this again: %w", err)
	}
	// Asking for the flag says more than comparing version numbers.
	help, err := d.run.output(ctx, anyDir, "compose", "up", "--help")
	if err != nil {
		return fmt.Errorf("could not ask docker compose what it can do: %w", err)
	}
	if !strings.Contains(help, "--wait-timeout") {
		return errors.New("docker compose is too old; update the Compose plugin to 2.17 or newer and run this again")
	}
	return nil
}

// daemonProblem says what to do when docker cannot reach its daemon.
func daemonProblem(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, exec.ErrNotFound):
		return fmt.Errorf("docker is not installed; install it (https://docs.docker.com/get-docker/)"+
			" and run this again: %w", err)
	case strings.Contains(err.Error(), "permission denied"):
		return fmt.Errorf("you may not use docker; add your user to the docker group"+
			" (sudo usermod -aG docker $USER), log in again and run this again: %w", err)
	default:
		return fmt.Errorf("docker does not answer; start it (sudo systemctl start docker, or open"+
			" Docker Desktop) and run this again: %w", err)
	}
}

func (d docker) rootless(ctx context.Context) (bool, error) {
	options, err := d.run.output(ctx, anyDir, "info", "--format", "{{json .SecurityOptions}}")
	if err != nil {
		return false, fmt.Errorf("could not ask docker how it runs: %w", err)
	}
	return strings.Contains(options, "name=rootless"), nil
}

// errNameTaken means that another folder name would do.
var errNameTaken = errors.New("pick another folder name")

// nameFree is what makes down safe: after it, everything under this project name is
// of this installation.
func (d docker) nameFree(ctx context.Context) error {
	name := projectName(d.dir)
	if name == "" {
		return fmt.Errorf("the folder name has no letter or digit for docker compose; %w", errNameTaken)
	}
	used, err := d.hasProject(ctx, name)
	if err == nil && !used {
		used, err = d.hasVolume(ctx, name)
	}
	if err != nil {
		return err
	}
	if used {
		return fmt.Errorf("docker already has containers or volumes of a project named %q; %w", name, errNameTaken)
	}
	return nil
}

// hasProject reports whether there are containers of the project, running or not.
func (d docker) hasProject(ctx context.Context, name string) (bool, error) {
	_, found, err := d.project(ctx, name)
	return found, err
}

// project finds the project among those with containers. file is its first compose file.
func (d docker) project(ctx context.Context, name string) (file string, found bool, err error) {
	out, err := d.run.output(ctx, anyDir, "compose", "ls", "-a", "--format", "json")
	if err != nil {
		return "", false, fmt.Errorf("could not list the compose projects: %w", err)
	}
	var projects []struct{ Name, ConfigFiles string }
	if err := json.Unmarshal([]byte(out), &projects); err != nil {
		return "", false, fmt.Errorf("could not read the list of compose projects: %w", err)
	}
	for _, p := range projects {
		if p.Name != name {
			continue
		}
		// The files are separated by commas, which a folder may have too.
		file, _, more := strings.Cut(p.ConfigFiles, "/"+composeFile+",")
		if more {
			file += "/" + composeFile
		}
		return file, true, nil
	}
	return "", false, nil
}

// hasVolume reports whether there is a volume of the project. One with the name that
// compose would give it counts without the label too: down --volumes removes it.
func (d docker) hasVolume(ctx context.Context, name string) (bool, error) {
	out, err := d.run.output(ctx, anyDir, "volume", "ls", "--format",
		`{{.Name}} {{.Label "com.docker.compose.project"}}`)
	if err != nil {
		return false, fmt.Errorf("could not list the volumes: %w", err)
	}
	for line := range strings.Lines(out) {
		volume, project, _ := strings.Cut(strings.TrimSpace(line), " ")
		if project == name || volume == name+"_data" || volume == name+"_db" || volume == name+"_rustfs" {
			return true, nil
		}
	}
	return false, nil
}

// composeConfig is what compose makes of the files of an installation.
type composeConfig struct {
	project string
	// images are those of the services, by the name of the service.
	images map[string]string
	// built has the services that compose builds here.
	built map[string]bool
	// database is that of the server.
	database databaseSettings
}

// errConfig has no message of compose, which can quote a secret of .env.
var errConfig = errors.New("docker compose cannot read the files")

// config reads the files in dir as up would.
func (d docker) config(ctx context.Context) (composeConfig, error) {
	config, ok := d.readFiles(ctx)
	if ok && config.project == "" {
		config.project = d.configName(ctx)
	}
	if !ok || config.project == "" {
		return composeConfig{}, errConfig
	}
	return config, nil
}

// readFiles is config, but with compose 2.17 the project is empty. ok is false if compose
// refuses the files: its message can have a secret, and its answer has them all.
func (d docker) readFiles(ctx context.Context) (config composeConfig, ok bool) {
	out, err := d.run.output(ctx, d.dir, d.compose("config", "--format", "json")...)
	var read struct {
		Name     string
		Services map[string]struct {
			Image       string
			Build       any
			Environment map[string]string
		}
	}
	if err != nil || json.Unmarshal([]byte(out), &read) != nil {
		return composeConfig{}, false
	}
	config = composeConfig{project: read.Name, images: map[string]string{}, built: map[string]bool{}}
	for name, service := range read.Services {
		config.images[name] = service.Image
		config.built[name] = service.Build != nil
	}
	setting := func(key string) string {
		return strings.ReplaceAll(read.Services["server"].Environment[key], "$$", "$") // as in expand
	}
	_, container := read.Services["db"]
	config.database = databaseSettings{
		driver: setting("DB_DRIVER"), host: setting("DB_HOST"), name: setting("DB_NAME"), user: setting("DB_USER"),
		container: container,
	}
	return config, true
}

// overrideFiles are what compose takes with compose.yaml if COMPOSE_FILE is not set: the
// first of them that is there.
var overrideFiles = []string{
	"compose.override.yml", overrideFile, "docker-compose.override.yml", "docker-compose.override.yaml",
}

// defaultNames are the files that compose reads in dir without COMPOSE_FILE.
func defaultNames(dir string) []string {
	for _, name := range overrideFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return []string{composeFile, name}
		}
	}
	return []string{composeFile}
}

// pathIn is the path of an entry of COMPOSE_FILE of the installation in dir.
func pathIn(dir, entry string) string {
	if !filepath.IsAbs(entry) {
		return filepath.Join(dir, entry)
	}
	return filepath.Clean(entry)
}

// entryNames reports whether an entry of COMPOSE_FILE is one of the files names of dir,
// written bare, with ./ or with the whole path. The file does not have to exist.
func entryNames(dir string, names ...string) func(entry string) bool {
	return func(entry string) bool {
		return slices.ContainsFunc(names, func(name string) bool { return pathIn(dir, entry) == pathIn(dir, name) })
	}
}

// probeFile is the name of the file that probe writes.
const probeFile = "probe.yaml"

// probe is what compose makes of a file with content and the .env of the installation. Only
// compose knows all the ways to write YAML and .env, so it is asked, with a file in the
// folder scratch. Neither the answer nor the error is for the user: both can have a secret.
func (d docker) probe(ctx context.Context, scratch string, content []byte, flags ...string) (string, error) {
	if err := writeFile(scratch, probeFile, content); err != nil {
		return "", err
	}
	d.files = []string{
		"--project-directory", d.dir, "--env-file", filepath.Join(d.dir, envFile), "-f", filepath.Join(scratch, probeFile),
	}
	return d.run.output(ctx, d.dir, d.compose(append([]string{"config", "--format", "json"}, flags...)...)...)
}

// expand fills the variables in values as compose does in a file of the installation.
func (d docker) expand(ctx context.Context, scratch string, values map[string]string) (map[string]string, error) {
	type service struct {
		Image       string            `json:"image"`
		Environment map[string]string `json:"environment"`
	}
	type project struct {
		Services map[string]service `json:"services"`
	}
	// JSON is YAML too.
	data, err := json.Marshal(project{map[string]service{"probe": {"probe", values}}})
	if err != nil {
		return nil, fmt.Errorf("ask docker compose for variables: %w", err)
	}
	out, err := d.probe(ctx, scratch, data)
	var read project
	if err != nil || json.Unmarshal([]byte(out), &read) != nil {
		return nil, errors.New("docker compose cannot fill in the variables of .env")
	}
	expanded := map[string]string{}
	for key, value := range read.Services["probe"].Environment {
		expanded[key] = strings.ReplaceAll(value, "$$", "$") // compose escapes it
	}
	return expanded, nil
}

// envValues are the values of keys as compose reads them in .env, "" for one that is not
// there. A line that somebody wrote by hand can have quotes, export, a comment or a variable.
func (d docker) envValues(ctx context.Context, keys ...string) (values map[string]string, err error) {
	// A folder of its own, as that of an update can be in use. Docker from a snap cannot see /tmp.
	scratch, err := os.MkdirTemp(d.dir, ".museion-read-*")
	if err != nil {
		return nil, fmt.Errorf("could not make a temporary folder in %s: %w", d.dir, err)
	}
	defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()
	variables := make(map[string]string, len(keys))
	for _, key := range keys {
		variables[key] = "${" + key + ":-}"
	}
	return d.expand(ctx, scratch, variables)
}

// pathSeparator is what splits COMPOSE_FILE, where set is COMPOSE_PATH_SEPARATOR.
func pathSeparator(set string) string { return cmp.Or(set, string(os.PathListSeparator)) }

// composeFiles are the paths of the compose files that up reads in d.dir, in their order.
func (d docker) composeFiles(ctx context.Context, scratch string) ([]string, error) {
	listed, err := d.expand(ctx, scratch, map[string]string{
		"FILES": "${COMPOSE_FILE:-}", "SEPARATOR": "${COMPOSE_PATH_SEPARATOR:-}",
	})
	if err != nil {
		return nil, fmt.Errorf("read COMPOSE_FILE: %w", err)
	}
	names := defaultNames(d.dir)
	if listed["FILES"] != "" {
		names = strings.Split(listed["FILES"], pathSeparator(listed["SEPARATOR"]))
	}
	paths := make([]string, len(names))
	for i, name := range names {
		paths[i] = pathIn(d.dir, name)
	}
	return paths, nil
}

// configName is the project in the YAML of compose, or "". Compose 2.17 has it only there.
// It is the first line, with quotes if it would be a number or the like without them.
func (d docker) configName(ctx context.Context) string {
	out, err := d.run.output(ctx, d.dir, "compose", "config", "--format", "yaml")
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(out, "\n")
	name, found := strings.CutPrefix(line, "name: ")
	if !found {
		return ""
	}
	return strings.Trim(strings.TrimSpace(name), `"'`)
}

// up also takes flags, such as --remove-orphans.
func (d docker) up(ctx context.Context, flags ...string) error {
	args := []string{"compose", "up", "-d", "--wait", "--wait-timeout", upWaitSeconds}
	return d.run.show(ctx, d.dir, append(args, flags...)...)
}

// rustfsFailed reports whether RustFS or the making of its bucket did not work.
func (d docker) rustfsFailed(ctx context.Context) bool {
	out, err := d.run.output(ctx, d.dir, "compose", "ps", "-a", "--format",
		"{{.Service}} {{.State}} {{.ExitCode}} {{.Health}}")
	if err != nil {
		return false
	}
	for line := range strings.Lines(out) {
		f := append(strings.Fields(line), "", "", "")
		switch {
		case f[0] == "bucket" && f[1] == "exited" && f[2] != "0",
			f[0] == "rustfs" && (f[1] == "restarting" || f[1] == "exited" || f[3] == "unhealthy"):
			return true
		}
	}
	return false
}

// removeRustFSVolume removes the volume of the RustFS of this project, best effort: it
// is for one that nothing was stored in, so that a leftover does not keep the name.
func (d docker) removeRustFSVolume(ctx context.Context) {
	_, _ = d.run.output(ctx, anyDir, "volume", "rm", projectName(d.dir)+"_rustfs")
}

// logs has no service names: without a database container there is no db to ask for.
func (d docker) logs(ctx context.Context) string {
	out, err := d.run.output(ctx, d.dir, "compose", "logs", "--no-color", "--tail", "20")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func (d docker) down(ctx context.Context) error {
	return d.run.show(ctx, d.dir, "compose", "down", "--volumes")
}

func (d docker) gateway(ctx context.Context) (string, error) {
	out, err := d.run.output(ctx, d.dir, "compose", "ps", "-q", "server")
	if err != nil {
		return "", fmt.Errorf("could not find the server container: %w", err)
	}
	id := strings.TrimSpace(out)
	if id == "" {
		return "", errors.New("the server container is not running")
	}
	out, err = d.run.output(ctx, d.dir, "inspect", "-f",
		"{{range .NetworkSettings.Networks}}{{.Gateway}} {{end}}", id)
	if err != nil {
		return "", fmt.Errorf("could not inspect the server container: %w", err)
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(out))
	if err != nil {
		return "", fmt.Errorf("the server's docker network has no single gateway address: %w", err)
	}
	return addr.String(), nil
}

// projectName is the name that compose gives the project in dir.
func projectName(dir string) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return -1
	}, strings.ToLower(filepath.Base(dir)))
	return strings.TrimLeft(name, "_-")
}
