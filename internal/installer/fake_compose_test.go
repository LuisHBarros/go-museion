package installer

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// releaseImages are the images that the compose files of a release name.
type releaseImages struct{ postgres, mysql, rustfs string }

var (
	oldImages = releaseImages{postgres: "postgres:18.1-alpine", mysql: "mysql:8.4.1", rustfs: "rustfs/rustfs:1.0.0"}
	newImages = releaseImages{postgres: "postgres:18.2-alpine", mysql: "mysql:8.4.2", rustfs: "rustfs/rustfs:1.1.0"}
)

type fakeService struct {
	Image       string            `json:"image,omitempty"`
	Build       string            `json:"build,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
}

// fakeProject is a compose file, or what compose makes of some. JSON is YAML too.
type fakeProject struct {
	Release  string                 `json:"x-release,omitempty"`
	Name     string                 `json:"name,omitempty"`
	Services map[string]fakeService `json:"services"`
}

func (p fakeProject) text() string {
	data, _ := json.Marshal(p) // cannot fail for strings and maps of them
	return string(data)
}

// releaseFiles are the compose files of a release, with the services, images and variables
// of the real ones that matter to an update. release makes the files of two differ.
func releaseFiles(release string, images releaseImages) fstest.MapFS {
	file := func(services map[string]fakeService) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(fakeProject{Release: release, Services: services}.text())}
	}
	museion := fakeService{
		Image: testImage + ":${MUSEION_VERSION:-latest}",
		Environment: map[string]string{
			"DB_DRIVER": "sqlite", "DB_NAME": testSQLitePath, "SETUP_TOKEN": "${SETUP_TOKEN:-}",
		},
	}
	database := func(driver, image string) *fstest.MapFile {
		client := fakeService{Environment: map[string]string{
			"DB_DRIVER": driver, "DB_HOST": "db", "DB_NAME": testDBName, "DB_USER": testDBUser, "DB_PASSWORD": "${DB_PASSWORD}",
		}}
		return file(map[string]fakeService{"migrate": client, "server": client, "db": {Image: image}})
	}
	return fstest.MapFS{
		composeFile:  file(map[string]fakeService{"migrate": museion, "server": museion}),
		postgresFile: database("postgres", images.postgres),
		mysqlFile:    database("mysql", images.mysql),
		rustfsFile:   file(map[string]fakeService{"rustfs": {Image: images.rustfs}, "bucket": {Image: images.rustfs}}),
	}
}

// overrides writes services to the override of the installation, lists it in .env, and makes
// all containers run with it.
func (b *updateBench) overrides(t *testing.T, services map[string]fakeService) {
	t.Helper()
	if err := writeFile(b.dir, overrideFile, []byte(fakeProject{Services: services}.text())); err != nil {
		t.Fatal(err)
	}
	if files := b.env(t, "COMPOSE_FILE"); !strings.Contains(files, overrideFile) {
		b.setEnv(t, "COMPOSE_FILE", files+":"+overrideFile)
	}
	b.compose.runAll(b.project(t))
}

// project is what compose makes of the files of the installation as they are now.
func (b *updateBench) project(t *testing.T) fakeProject {
	t.Helper()
	call, err := parseCompose(b.dir, []string{"up"})
	if err != nil {
		t.Fatal(err)
	}
	project, err := call.project()
	if err != nil {
		t.Fatal(err)
	}
	return project
}

// fakeCompose answers `docker compose config` and `pull` from the files that they name, as
// compose does, and the docker commands about images. It takes only flags of compose 2.17.0.
type fakeCompose struct {
	fakeContainers
	old    bool     // like 2.17.0, without the name in the JSON
	local  []string // the images on this machine
	pulled []string // also those that failed
	checks []stagedCheck
	// yaml has the JSON of the YAML that a test writes: this compose reads only JSON.
	yaml map[string]string
	// onCheck and onPull, if set, say what happens instead of an answer or before a download.
	onCheck func() (answer string, err error)
	onPull  func(image string) error
}

// stagedCheck is what compose found when it was asked about files that the command names,
// with another .env than that of the installation.
type stagedCheck struct {
	projectDir string
	names      []string
	contents   []string
	env        string
	open       []string // of .env and its folder, those that others can read
}

func (c *fakeCompose) docker(dir string, args []string) (string, error) {
	image := args[len(args)-1]
	here := slices.Contains(c.local, image)
	call := strings.Join(args, " ") + " "
	switch {
	case args[0] == "compose":
		return c.runCompose(dir, args[1:])
	case args[0] == "ps":
		return c.list(args[1:])
	case strings.HasPrefix(call, "container ls "), strings.HasPrefix(call, "container ps "):
		return c.list(args[2:])
	case args[0] == "pull", strings.HasPrefix(call, "image pull "):
		return "", c.pull(image)
	case strings.HasPrefix(call, "image inspect ") && !here:
		return "", errors.New("no such image: " + image)
	case here:
		return "sha256:0123456789ab\n", nil
	}
	return "", nil
}

func (c *fakeCompose) pull(image string) error {
	c.pulled = append(c.pulled, image)
	if c.onPull != nil {
		if err := c.onPull(image); err != nil {
			return err
		}
	}
	c.local = append(c.local, image)
	return nil
}

func (c *fakeCompose) runCompose(dir string, args []string) (string, error) {
	call, err := parseCompose(dir, args)
	if err != nil {
		return "", err
	}
	switch call.command {
	case "config":
		return c.config(call)
	case "pull":
		return "", c.pullServices(call)
	}
	return "", c.runContainers(dir, call)
}

func (c *fakeCompose) config(call composeCommand) (string, error) {
	if data, ok, err := c.extension(call); ok {
		return data, err
	}
	project, err := call.project()
	if err != nil {
		return "", err
	}
	if call.staged && call.envFile != filepath.Join(call.projectDir, envFile) {
		check, err := newStagedCheck(call)
		if err != nil {
			return "", err
		}
		c.checks = append(c.checks, check)
		if c.onCheck != nil {
			return c.onCheck()
		}
	}
	if !strings.Contains(strings.Join(call.args, " "), "json") {
		return "name: " + project.Name + "\nservices: {}\n", nil
	}
	if c.old {
		project.Name = ""
	}
	return escaped(project.text()), nil
}

var fakeExtension = regexp.MustCompile(`(?ms)\A(?:services: .*?\n)?(x-[\w-]+):\n(.*)\z`)

// escaped is how compose prints a configuration: a $ that is left is written $$.
func escaped(config string) string { return strings.ReplaceAll(config, "$", "$$") }

// extension answers for a file with a field that begins with x-, with the YAML of another
// file in it. Compose reads that as data, and fills in the variables if it is not told not to.
func (c *fakeCompose) extension(call composeCommand) (answer string, ok bool, err error) {
	if len(call.files) != 1 {
		return "", false, nil
	}
	file, err := os.ReadFile(call.files[0])
	if err != nil {
		return "", false, nil //nolint:nilerr // project says it
	}
	match := fakeExtension.FindStringSubmatch(string(file))
	if match == nil {
		return "", false, nil
	}
	text := strings.TrimSpace(strings.ReplaceAll("\n"+match[2], "\n ", "\n"))
	parsed, known := c.yaml[text]
	switch {
	case text == "":
		parsed = "null"
	case known:
	case json.Valid([]byte(text)):
		parsed = text
	default:
		return "", true, errors.New("yaml: cannot read SETUPTOKEN234567")
	}
	if !slices.Contains(call.args, "--no-interpolate") {
		env, err := os.ReadFile(call.envFile)
		if err != nil {
			return "", true, err
		}
		parsed = escaped(fill(string(env), parsed))
	}
	return `{"services":{},"` + match[1] + `":` + parsed + `}`, true, nil
}

// fill puts the values of env in the place of the variables of text.
func fill(env, text string) string {
	return fakeVariable.ReplaceAllStringFunc(text, func(variable string) string {
		return valueOf(variable, func(name string) string { return lastValue(env, name) })
	})
}

// valueOf is what compose puts in the place of $$, of a variable, which value knows, or of
// an escape between double quotes.
func valueOf(found string, value func(name string) string) string {
	switch {
	case found == "$$":
		return "$"
	case found[0] == '\\':
		return found[1:]
	}
	parts := fakeVariable.FindStringSubmatch(found)
	return cmp.Or(value(parts[1]), parts[2])
}

func (c *fakeCompose) pullServices(call composeCommand) error {
	project, err := call.project()
	if err != nil {
		return err
	}
	names, ignoreFailures, err := pullArguments(call.args)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		names = slices.Collect(maps.Keys(project.Services)) // compose then pulls them all
	}
	var images []string
	for _, name := range names {
		service, ok := project.Services[name]
		if !ok {
			return errors.New("no such service: " + name)
		}
		images = append(images, service.Image)
	}
	slices.Sort(images)
	for _, image := range slices.Compact(images) {
		if err := c.pull(image); err != nil && !ignoreFailures {
			return err
		}
	}
	return nil
}

func pullArguments(args []string) (names []string, ignoreFailures bool, err error) {
	for _, arg := range args {
		switch {
		case arg == "--ignore-pull-failures":
			ignoreFailures = true
		case slices.Contains([]string{"-q", "--quiet", "--ignore-buildable"}, arg):
		case strings.HasPrefix(arg, "-"):
			return nil, false, errors.New("unknown flag: " + arg)
		default:
			names = append(names, arg)
		}
	}
	return names, ignoreFailures, nil
}

// composeCommand is a command of compose, with the files that it reads.
type composeCommand struct {
	projectDir, envFile string
	files               []string
	staged              bool // the command names the files
	command             string
	args                []string
}

func parseCompose(dir string, args []string) (composeCommand, error) {
	var call composeCommand
	path := func(value string) string {
		if filepath.IsAbs(value) {
			return value
		}
		return filepath.Join(dir, value)
	}
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		name, value, inline := strings.Cut(args[0], "=")
		args = args[1:]
		if !inline && len(args) > 0 {
			value, args = args[0], args[1:]
		}
		switch name {
		case "--project-directory":
			call.projectDir = path(value)
		case "--env-file":
			call.envFile = path(value)
		case "-f", "--file":
			call.files = append(call.files, path(value))
		case "-p", "--project-name":
		default:
			return composeCommand{}, errors.New("unknown flag: " + name)
		}
	}
	if len(args) > 0 {
		call.command, call.args = args[0], args[1:]
	}
	if !slices.Contains([]string{"config", "pull", "up"}, call.command) {
		return call, nil // it reads no files
	}
	return call.withDefaults(dir)
}

// withDefaults fills in what the command does not name.
func (call composeCommand) withDefaults(dir string) (composeCommand, error) {
	call.staged = len(call.files) > 0
	if call.projectDir == "" {
		call.projectDir = dir
		if call.staged {
			call.projectDir = filepath.Dir(call.files[0])
		}
	}
	call.envFile = cmp.Or(call.envFile, filepath.Join(call.projectDir, envFile))
	if call.staged {
		return call, nil
	}
	env, err := os.ReadFile(call.envFile)
	if err != nil {
		return composeCommand{}, err
	}
	listed := lastValue(string(env), "COMPOSE_FILE")
	if listed == "" {
		call.files = append(call.files, filepath.Join(dir, composeFile))
		// Compose takes the first of these that is there.
		for _, name := range []string{"compose.override.yml", overrideFile} {
			if path := filepath.Join(dir, name); exists(path) {
				call.files = append(call.files, path)
				break
			}
		}
		return call, nil
	}
	for name := range strings.SplitSeq(listed, cmp.Or(lastValue(string(env), "COMPOSE_PATH_SEPARATOR"), ":")) {
		if !filepath.IsAbs(name) {
			name = filepath.Join(dir, name)
		}
		call.files = append(call.files, name)
	}
	return call, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

var (
	fakeVariable = regexp.MustCompile(`\$\$|\$\{(\w+)(?::-([^}]*))?\}`)
	// fakeQuoted also finds the escapes between double quotes.
	fakeQuoted = regexp.MustCompile(`\\[\\"$]|` + fakeVariable.String())
)

// project is what compose makes of the files: a later one wins, and .env fills them in.
func (call composeCommand) project() (fakeProject, error) {
	data, err := os.ReadFile(call.envFile)
	if err != nil {
		return fakeProject{}, err
	}
	env := string(data)
	project := fakeProject{
		Name:     cmp.Or(lastValue(env, "COMPOSE_PROJECT_NAME"), projectName(call.projectDir)),
		Services: map[string]fakeService{},
	}
	for _, file := range call.files {
		data, err := os.ReadFile(file)
		if err != nil {
			return fakeProject{}, err
		}
		text := fill(env, string(data))
		var read fakeProject
		if err := json.Unmarshal([]byte(text), &read); err != nil {
			if strings.HasPrefix(text, "{") {
				return fakeProject{}, fmt.Errorf("%s: %w", file, err)
			}
			continue // YAML of the owner: this compose knows only that it is there
		}
		for name, service := range read.Services {
			project.Services[name] = project.Services[name].with(service)
		}
	}
	return project, nil
}

// with is s with what a later file says about it.
func (s fakeService) with(later fakeService) fakeService {
	merged := fakeService{Image: cmp.Or(later.Image, s.Image), Build: cmp.Or(later.Build, s.Build), Environment: map[string]string{}}
	maps.Copy(merged.Environment, s.Environment)
	maps.Copy(merged.Environment, later.Environment)
	return merged
}

var fakeEnvLine = regexp.MustCompile(`^(?:export\s+)?(\w+)\s*[=:]\s*(?:"((?:\\.|[^"\\])*)"|'([^']*)'|(.*?))(?:\s+#.*)?$`)

// lastValue is the value of key in the text of a .env, without the quotes, the export and
// the comment that compose takes, and with the variables of earlier lines filled in, but
// not between single quotes. The last line of a key wins.
func lastValue(env, key string) string {
	values := map[string]string{}
	earlier := func(name string) string { return values[name] }
	for line := range strings.Lines(env) {
		if m := fakeEnvLine.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			filled := func(found string) string { return valueOf(found, earlier) }
			// Of the three ways to write it, one is not empty.
			values[m[1]] = fakeQuoted.ReplaceAllStringFunc(m[2], filled) + m[3] +
				fakeVariable.ReplaceAllStringFunc(m[4], filled)
		}
	}
	return values[key]
}

func newStagedCheck(call composeCommand) (stagedCheck, error) {
	check := stagedCheck{projectDir: call.projectDir}
	for _, file := range call.files {
		data, err := os.ReadFile(file)
		if err != nil {
			return stagedCheck{}, err
		}
		check.names = append(check.names, filepath.Base(file))
		check.contents = append(check.contents, string(data))
	}
	env, err := os.ReadFile(call.envFile)
	if err != nil {
		return stagedCheck{}, err
	}
	check.env = string(env)
	for _, path := range []string{filepath.Dir(call.envFile), call.envFile} {
		info, err := os.Stat(path)
		if err != nil {
			return stagedCheck{}, err
		}
		if info.Mode().Perm()&0o077 != 0 {
			check.open = append(check.open, path)
		}
	}
	return check, nil
}
