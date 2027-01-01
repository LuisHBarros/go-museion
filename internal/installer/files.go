package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const (
	composeFile  = "compose.yaml"
	postgresFile = "compose.postgres.yaml"
	mysqlFile    = "compose.mysql.yaml"
	rustfsFile   = "compose.rustfs.yaml"
	overrideFile = "compose.override.yaml"
	envFile      = ".env"

	// envMarker is the first line of the .env files that the installer writes.
	envMarker = "# Written by museion install."

	// imageUID is the user and group of the containers, see the Dockerfile, and
	// rustfsUID that of RustFS, see compose.rustfs.yaml.
	imageUID  = 65532
	rustfsUID = 10001

	// Where compose.rustfs.yaml takes the folder and the user of RustFS from.
	rustfsDataKey = "MUSEION_RUSTFS_DATA"
	rustfsUserKey = "MUSEION_RUSTFS_USER"

	// hostAlias is how a container reaches the machine that runs it.
	hostAlias = "host.docker.internal"
)

// bareValue matches the values that compose reads the same without quotes.
var bareValue = regexp.MustCompile(`^[A-Za-z0-9_./:,@%+=-]*$`)

// quotedEscapes is all that compose needs escaped between double quotes to give back
// exactly the same text: the other characters stand for themselves.
var quotedEscapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)

// The keys of .env that only the installer reads, to go on after an interruption.
const (
	// s3Key is pending while the S3 that the user chose is not set up.
	s3Key     = "MUSEION_S3"
	s3Pending = "pending"
	s3Done    = "done"
)

// writeFiles writes the files of an installation in a.Dir, and replaces those of an
// earlier call. .env comes last: with its marker the folder counts as installed. If the
// first call fails, it removes what it made, so that the folder can be used again.
func writeFiles(compose fs.FS, a answers, g generated) (err error) {
	if _, statErr := os.Lstat(filepath.Join(a.Dir, envFile)); errors.Is(statErr, fs.ErrNotExist) {
		made := missing(a)
		defer func() {
			if err != nil {
				err = errors.Join(err, removeMade(made))
			}
		}()
	}
	if err := os.MkdirAll(a.Dir, 0o700); err != nil {
		return fmt.Errorf("create the installation folder: %w", err)
	}
	if a.DataDir != "" {
		if err := makeDataDir(a.DataDir, g.User, imageUID); err != nil {
			return fmt.Errorf("create the data folder: %w", err)
		}
	}
	if err := makeRustFSDir(a.S3, g.User); err != nil {
		return err
	}
	names, err := writeCompose(compose, a)
	if err != nil {
		return err
	}
	override, err := overrideYAML(a, g)
	if err != nil {
		return err
	}
	if override != nil {
		if err := writeFile(a.Dir, overrideFile, override); err != nil {
			return err
		}
		names = append(names, overrideFile)
	}
	if err := removeStale(a.Dir, names); err != nil {
		return err
	}
	return writeFile(a.Dir, envFile, envContent(names, a, g))
}

// missing lists what writeFiles may make and is not there yet, the deepest first: the
// data folder with its parents, the files and the installation folder.
func missing(a answers) []string {
	var paths []string
	add := func(path string) {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			paths = append(paths, path)
		}
	}
	// The data folders are often inside the installation folder.
	for _, folder := range []string{a.S3.Folder, a.DataDir} {
		if folder == "" {
			continue
		}
		for dir := folder; dir != a.Dir && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			add(dir)
		}
	}
	for _, name := range []string{composeFile, postgresFile, mysqlFile, rustfsFile, overrideFile} {
		add(filepath.Join(a.Dir, name))
	}
	add(a.Dir)
	return paths
}

// removeMade removes the paths that exist now. A folder that has something in it stays.
func removeMade(paths []string) error {
	var failed error
	for _, path := range paths {
		err := os.Remove(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
			failed = errors.Join(failed, fmt.Errorf("remove what was made: %w", err))
		}
	}
	return failed
}

// writeCompose copies compose.yaml and the files of the database and of RustFS that
// run in containers.
func writeCompose(compose fs.FS, a answers) ([]string, error) {
	names := []string{composeFile}
	switch {
	case a.DB.External:
	case a.DB.Driver == driverPostgres:
		names = append(names, postgresFile)
	case a.DB.Driver == driverMySQL:
		names = append(names, mysqlFile)
	}
	if a.S3.Kind == storageRustFS {
		names = append(names, rustfsFile)
	}
	for _, name := range names {
		if err := copyFile(compose, a.Dir, name); err != nil {
			return nil, err
		}
	}
	return names, nil
}

func copyFile(compose fs.FS, dir, name string) error {
	data, err := fs.ReadFile(compose, name)
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	return writeFile(dir, name, data)
}

// applyStorage makes the installation in dir use the storage s: the compose files that
// run, and the keys in .env. It is for a storage that was chosen or changed after
// writeFiles. user is generated.User. The next up must have --remove-orphans.
func applyStorage(ctx context.Context, compose fs.FS, d docker, s s3, user string) error {
	dir := d.dir
	read, err := d.envValues(ctx, "COMPOSE_FILE", "COMPOSE_PATH_SEPARATOR")
	if err != nil {
		return err
	}
	separator := pathSeparator(read["COMPOSE_PATH_SEPARATOR"])
	names := storageFiles(dir, read["COMPOSE_FILE"], separator, s.Kind == storageRustFS)
	if err := makeRustFSDir(s, user); err != nil {
		return err
	}
	if s.Kind == storageRustFS {
		if err := copyFile(compose, dir, rustfsFile); err != nil {
			return err
		}
	}
	if err := addHostAlias(compose, dir, s); err != nil {
		return err
	}
	env := map[string]string{
		"COMPOSE_FILE":          strings.Join(names, separator),
		"AWS_ACCESS_KEY_ID":     s.AccessKey,
		"AWS_SECRET_ACCESS_KEY": s.SecretKey,
		"AWS_REGION":            s.Region,
	}
	// Without a folder, what .env has stays: a continued installation does not know it.
	for _, v := range rustfsEnv(s, user) {
		env[v[0]] = v[1]
	}
	if err := setEnv(dir, env); err != nil {
		return err
	}
	if s.Kind == storageRustFS {
		return nil
	}
	return removeFiles(dir, rustfsFile)
}

// storageFiles is COMPOSE_FILE, which was listed, with or without that of RustFS. The
// override stays last, so that it wins.
func storageFiles(dir, listed, separator string, rustfs bool) []string {
	var names []string
	if listed != "" {
		names = strings.Split(listed, separator)
	} else {
		// What compose reads without COMPOSE_FILE.
		names = []string{composeFile}
		if _, err := os.Stat(filepath.Join(dir, overrideFile)); err == nil {
			names = append(names, overrideFile)
		}
	}
	names = slices.DeleteFunc(names, func(n string) bool { return n == rustfsFile })
	if !rustfs {
		return names
	}
	at := slices.Index(names, overrideFile)
	if at < 0 {
		at = len(names)
	}
	return slices.Insert(names, at, rustfsFile)
}

// addHostAlias replaces a compose.yaml that lets the server reach no endpoint on this
// machine: that of a version before this one.
func addHostAlias(compose fs.FS, dir string, s s3) error {
	if s.serverEndpoint() == s.Endpoint {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, composeFile)) // #nosec G304 -- the folder the user chose
	if err != nil {
		return fmt.Errorf("read compose.yaml: %w", err)
	}
	if bytes.Contains(data, []byte(hostAlias+":host-gateway")) {
		return nil
	}
	return copyFile(compose, dir, composeFile)
}

// rustfsEnv says where RustFS keeps its data, if that is a folder.
func rustfsEnv(s s3, user string) [][2]string {
	if s.Kind != storageRustFS || s.Folder == "" {
		return nil
	}
	env := [][2]string{{rustfsDataKey, s.Folder}}
	if user != "" {
		env = append(env, [2]string{rustfsUserKey, user})
	}
	return env
}

// makeRustFSDir creates the data folder of RustFS, if it has one.
func makeRustFSDir(s s3, user string) error {
	if s.Kind != storageRustFS || s.Folder == "" {
		return nil
	}
	if err := makeDataDir(s.Folder, user, rustfsUID); err != nil {
		return fmt.Errorf("create the data folder of RustFS: %w", err)
	}
	return nil
}

// hasEnvLine reports whether the .env of dir sets key to value.
func hasEnvLine(dir, key, value string) bool {
	raw, err := readEnv(dir, key)
	return err == nil && key+"="+raw == envLine(key, value)
}

// removeStale removes the compose files of an earlier answer, so that someone who
// names them by hand does not get them back.
func removeStale(dir string, keep []string) error {
	var stale []string
	for _, name := range []string{postgresFile, mysqlFile, rustfsFile, overrideFile} {
		if !slices.Contains(keep, name) {
			stale = append(stale, name)
		}
	}
	return removeFiles(dir, stale...)
}

// removeFiles removes the files of dir that exist.
func removeFiles(dir string, names ...string) error {
	for _, name := range names {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove the old %s: %w", name, err)
		}
	}
	return nil
}

// writeFile replaces dir/name in one step, readable by this user only.
func writeFile(dir, name string, data []byte) (err error) {
	tmp, err := os.CreateTemp(dir, name+".*") // mode 0600
	if err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("write %s: %w", name, errors.Join(err, os.Remove(tmp.Name())))
		}
	}()
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

// makeDataDir creates a data folder so that the containers that write in it can. image
// is the user and group that they run as if user is empty.
func makeDataDir(dir, user string, image int) error {
	uid, gid, chown, err := dataOwner(user, os.Geteuid(), image)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !chown {
		return nil
	}
	return os.Chown(dir, uid, gid)
}

// dataOwner says who must own a data folder, and whether the installer, running as
// euid, has to give it to them. user is generated.User.
func dataOwner(user string, euid, image int) (uid, gid int, chown bool, err error) {
	if user == "" {
		if euid != 0 && euid != image {
			return 0, 0, false, fmt.Errorf("the containers run as user %d, which cannot write in a folder of user %d", image, euid)
		}
		return image, image, euid == 0, nil
	}
	u, g, ok := strings.Cut(user, ":")
	uid, uidErr := strconv.Atoi(u)
	gid, gidErr := strconv.Atoi(g)
	if !ok || uidErr != nil || gidErr != nil {
		return 0, 0, false, fmt.Errorf("container user %q is not uid:gid", user)
	}
	// Only root can give a folder away; anyone else created it as themselves.
	return uid, gid, euid == 0, nil
}

// envContent is the .env of an installation that uses the compose files in names.
func envContent(names []string, a answers, g generated) []byte {
	var b bytes.Buffer
	b.WriteString(envMarker + "\n")
	add := func(key, value string) { b.WriteString(envLine(key, value) + "\n") }

	add("COMPOSE_FILE", strings.Join(names, ":"))
	// So that a folder that is renamed keeps its containers and volumes.
	add("COMPOSE_PROJECT_NAME", projectName(a.Dir))
	add("MUSEION_VERSION", g.Version)
	add("MUSEION_PORT", a.Port)
	add("SETUP_TOKEN", g.SetupToken)
	switch {
	case a.DB.External:
		add("DB_PASSWORD", a.DB.Password)
	case a.DB.Driver != driverSQLite:
		add("DB_PASSWORD", g.DBPassword)
	}
	if a.ImportDir != "" {
		add("LIBRARY_PATHS", "/library")
		add("SCAN_INTERVAL", a.ScanInterval)
	}
	for _, v := range rustfsEnv(a.S3, g.User) {
		add(v[0], v[1])
	}
	if a.S3.enabled() {
		add(s3Key, s3Pending)
		// Without keys the variables stay unset, so that the IAM role is used.
		for _, v := range [][2]string{
			{"AWS_ACCESS_KEY_ID", a.S3.AccessKey},
			{"AWS_SECRET_ACCESS_KEY", a.S3.SecretKey},
			{"AWS_REGION", a.S3.Region},
		} {
			if v[1] != "" {
				add(v[0], v[1])
			}
		}
	}
	return b.Bytes()
}

// envLine is KEY=value as compose reads it back.
func envLine(key, value string) string {
	if bareValue.MatchString(value) {
		return key + "=" + value
	}
	return key + `="` + quotedEscapes.Replace(value) + `"`
}

// service is what compose.override.yaml adds to one service.
type service struct {
	user   string
	env    [][2]string // name and YAML value
	mounts []mount
}

type mount struct {
	source, target string
	readOnly       bool
}

// overrideYAML is compose.override.yaml, or nil if the other files are enough.
func overrideYAML(a answers, g generated) ([]byte, error) {
	var both service
	if a.DataDir != "" {
		both.user = g.User
		both.mounts = []mount{{source: a.DataDir, target: "/data"}}
	}
	if a.DB.External {
		both.env = externalDB(a.DB)
	}
	server := both
	if a.ImportDir != "" {
		server.mounts = append(slices.Clone(both.mounts), mount{source: a.ImportDir, target: "/library", readOnly: true})
	}

	var b bytes.Buffer
	b.WriteString("# Written by museion install, which replaces it. Compose reads $$ as $.\nservices:\n")
	empty := b.Len()
	for _, s := range []struct {
		name string
		add  service
	}{{"migrate", both}, {"server", server}} {
		if err := writeService(&b, s.name, s.add); err != nil {
			return nil, err
		}
	}
	if b.Len() == empty {
		return nil, nil
	}
	return b.Bytes(), nil
}

// externalDB is the environment for a database server that is already there. The
// password stays in .env.
func externalDB(db database) (env [][2]string) {
	host := db.Host
	if slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, strings.ToLower(host)) {
		// In a container, localhost is the container itself.
		// compose.yaml gives the containers this name for the machine.
		host = hostAlias
	}
	for _, v := range [][2]string{
		{"DB_DRIVER", db.Driver},
		{"DB_HOST", host},
		{"DB_PORT", db.Port},
		{"DB_NAME", db.Name},
		{"DB_USER", db.User},
	} {
		env = append(env, [2]string{v[0], literal(v[1])})
	}
	return append(env, [2]string{"DB_PASSWORD", "${DB_PASSWORD}"})
}

// literal is s as a YAML string that compose takes as it is: a JSON string is valid
// YAML, and a doubled $ is not interpolated.
func literal(s string) string {
	// Marshal cannot fail for a string.
	data, _ := json.Marshal(strings.ReplaceAll(s, "$", "$$"))
	return string(data)
}

// writeService adds one service to the override, or nothing if s is empty.
func writeService(b *bytes.Buffer, name string, s service) error {
	if s.user == "" && len(s.env) == 0 && len(s.mounts) == 0 {
		return nil
	}
	lines := []string{"  " + name + ":"}
	if s.user != "" {
		lines = append(lines, "    user: "+literal(s.user))
	}
	if len(s.env) > 0 {
		lines = append(lines, "    environment:")
		for _, v := range s.env {
			lines = append(lines, "      "+v[0]+": "+v[1])
		}
	}
	if len(s.mounts) > 0 {
		lines = append(lines, "    volumes:")
		for _, m := range s.mounts {
			// The long form, as a path may have a colon. Docker must not create a
			// folder that is gone: the server would start with an empty one.
			lines = append(lines,
				"      - type: bind",
				"        source: "+literal(m.source),
				"        target: "+m.target,
				"        read_only: "+strconv.FormatBool(m.readOnly),
				"        bind: {create_host_path: false}")
		}
	}
	_, err := b.WriteString(strings.Join(lines, "\n") + "\n")
	return err
}

// envKeyLine finds the key that a line of .env sets, in every form that compose takes:
// with export or spaces before it, and = or : after it.
var envKeyLine = regexp.MustCompile(`^[\s\v\x{85}\p{Z}]*(?:export\s+)?(\w+)[\s\v\x{85}\x{a0}]*[=:]`)

// envKey is the key that the line sets, or "".
func envKey(line string) string {
	if m := envKeyLine.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}

// setEnv changes or adds keys in the .env of dir, and keeps the other lines.
func setEnv(dir string, values map[string]string) error {
	data, err := os.ReadFile(filepath.Join(dir, envFile)) // #nosec G304 -- the folder the user chose
	if err != nil {
		return fmt.Errorf("read .env: %w", err)
	}
	left := maps.Clone(values)
	var lines []string
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSuffix(line, "\n")
		key := envKey(line)
		value, change := values[key]
		if !change {
			lines = append(lines, line)
			continue
		}
		// The first line of a key gets the value, and later ones, which would win, go.
		if _, first := left[key]; first {
			lines = append(lines, envLine(key, value))
			delete(left, key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(left)) {
		lines = append(lines, envLine(key, left[key]))
	}
	return writeFile(dir, envFile, []byte(strings.Join(lines, "\n")+"\n"))
}

// readEnv returns the value of a bare KEY=value line, as the installer writes it, or "" if
// .env has none. What somebody may have written otherwise is read with docker.envValues.
func readEnv(dir, key string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, envFile)) // #nosec G304 -- the folder the user chose
	if err != nil {
		return "", fmt.Errorf("read .env: %w", err)
	}
	var value string
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), key+"="); ok {
			value = v // the last one wins, as in compose
		}
	}
	return value, nil
}

// installed reports whether dir has an installation that this installer wrote.
func installed(dir string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, envFile)) // #nosec G304 -- the folder the user chose
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read .env: %w", err)
	}
	first, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimRight(first, "\r") == envMarker, nil
}
