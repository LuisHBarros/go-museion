package installer

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	// proxyKey is in .env if the user has a proxy on this machine. It stays proxyPending
	// until the server trusts it, so that a continued installation still does that: the
	// gateway is only known once the containers run. Then it has what the installer put
	// in TRUSTED_PROXIES, to tell it from what the user writes there.
	proxyKey     = "MUSEION_PROXY"
	proxyPending = "pending"
	// defaultPort is the one of compose.yaml.
	defaultPort   = "8000"
	logoutTimeout = 10 * time.Second
)

// How to go on once the folder has files, added to what went wrong. %s is the folder.
const (
	hintAgain = "%s keeps the settings: run the installer again with that folder to go on"
	// The containers and volumes are removed, so a deleted folder can be used again.
	hintFailed = "%s keeps the settings that did not work: fix the files there and run the installer again" +
		" with that folder, or delete the folder to answer the questions again"
	hintBroken = "to go on, fix .env or compose.override.yaml in %s and run the installer again with that folder;" +
		" to start over, run `docker compose down --volumes` there, which deletes the data in Docker volumes," +
		" and delete the folder"
	// With an account, the installer asks nothing any more.
	hintNoS3 = "the server in %s runs and has your account, and the installer does not ask about the object storage again; " +
		s3ByHand
)

// s3ByHand is how to set up object storage without the installer. The server takes the
// keys from its environment only.
const s3ByHand = "to set up the object storage by hand, see that .env has its keys as AWS_ACCESS_KEY_ID and" +
	" AWS_SECRET_ACCESS_KEY (none with an IAM role), run `docker compose up -d`, then pick S3 in Settings in" +
	" the web app"

// installer is one run of the installer.
type installer struct {
	opts      Options
	ask       questions
	askUpdate updateQuestions
	runner    runner
	out       output
	newClient func(port string) *client
	uid, gid  int
	portFree  func(port string) error
	// hint says how to go on after an error, once there is something to go on with.
	hint string
	// dataUser is generated.User of a new installation, for a data folder made later.
	dataUser string
	// fresh means that this run made everything that the project has.
	fresh bool
}

func (in *installer) run(ctx context.Context) error {
	err := in.pickFolder(ctx)
	if err == nil {
		return nil
	}
	// Whatever failed after Ctrl-C failed because of it.
	if ctx.Err() != nil {
		err = ErrCancelled
	}
	if in.hint != "" {
		err = fmt.Errorf("%w; %s", err, in.hint)
	}
	return err
}

func (in *installer) pickFolder(ctx context.Context) error {
	in.out.title("Install museion " + in.opts.Version)
	var a answers
	problem := ""
	for {
		if err := in.ask.folder(ctx, &a, problem); err != nil {
			return err
		}
		d := docker{run: in.runner, dir: a.Dir}
		if err := d.check(ctx); err != nil {
			return err
		}
		found, err := installed(a.Dir)
		if err != nil {
			return fmt.Errorf("could not look for an installation in %s: %w", a.Dir, err)
		}
		if found {
			return in.resume(ctx, d, &a)
		}
		// Before anything is made: this is what lets start remove what did not work.
		err = d.nameFree(ctx)
		if err == nil {
			return in.install(ctx, d, &a)
		}
		if !errors.Is(err, errNameTaken) {
			return err
		}
		problem = err.Error()
	}
}

// install is a new installation. The project name is free, see nameFree.
func (in *installer) install(ctx context.Context, d docker, a *answers) error {
	if err := in.ask.settings(ctx, a); err != nil {
		return err
	}
	g := generated{Version: in.opts.Version, SetupToken: rand.Text(), DBPassword: rand.Text()}
	var err error
	if g.User, err = in.containerUser(ctx, d, a.DataDir); err != nil {
		return err
	}
	in.dataUser = g.User
	in.fresh = true
	if err := in.start(ctx, d, a, g); err != nil {
		return err
	}
	in.out.step("The server is running")
	if a.Proxy {
		if err := in.trustProxy(ctx, d, proxyPending); err != nil {
			return err
		}
	}
	problem, err := in.firstSignIn(ctx, d, a, g.SetupToken)
	if err != nil {
		return err
	}
	in.out.done(*a, problem)
	return nil
}

// firstSignIn makes the first account of a new installation and, signed in with it, sets
// up the object storage. An existing database may have accounts already: then neither can
// be done, and s3Problem says so if object storage was wanted.
func (in *installer) firstSignIn(ctx context.Context, d docker, a *answers, setupToken string) (s3Problem string, err error) {
	c := in.newClient(a.Port)
	needed, err := needsAccount(ctx, c)
	if err != nil {
		return "", err
	}
	if !needed {
		in.out.step("The database already has accounts: sign in with one of them")
		a.Account = account{} // it was not made
		if !a.S3.enabled() {
			return "", nil
		}
		return "it was not set up, because that needs a sign-in" + inSettings(a.S3), nil
	}
	if err := in.register(ctx, c, a, setupToken); err != nil {
		return "", err
	}
	if !a.S3.enabled() {
		return "", nil
	}
	running := a.S3 // writeFiles gave the containers these keys
	return in.storeOnS3(ctx, d, c, a, &running)
}

func needsAccount(ctx context.Context, c *client) (bool, error) {
	needed, err := c.needsSetup(ctx)
	if err != nil {
		return false, fmt.Errorf("could not ask the server whether it has an account: %w", err)
	}
	return needed, nil
}

// containerUser is who the containers must run as to write in the folder dataDir, or
// empty for the user of the image.
func (in *installer) containerUser(ctx context.Context, d docker, dataDir string) (string, error) {
	if dataDir == "" {
		return "", nil // a volume gets the owner that the image wants
	}
	rootless, err := d.rootless(ctx)
	switch {
	case err != nil:
		return "", err
	case rootless:
		return "0:0", nil // root in the container is the user on the host
	case in.uid == 0:
		return "", nil // writeFiles gives the folder to the user of the image
	default:
		return fmt.Sprintf("%d:%d", in.uid, in.gid), nil
	}
}

// start writes the files and starts the containers. While they do not start, it removes
// them and asks again for what is wrong: RustFS, if it is what failed, or else the
// database, the likeliest thing. If none of them ran, so that there are no logs, neither
// is the reason.
func (in *installer) start(ctx context.Context, d docker, a *answers, g generated) error {
	for {
		if err := in.write(*a, g); err != nil {
			return err
		}
		in.hint = fmt.Sprintf(hintAgain, a.Dir)
		in.out.busy("Starting the server; the first time, Docker downloads it")
		err := d.up(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		logs, rustfs, downError := in.removeFailed(ctx, d, a)
		if downError != nil {
			return downError
		}
		if err := in.notTheDatabase(a, logs, err); err != nil {
			return err
		}
		in.hint = fmt.Sprintf(hintFailed, a.Dir)
		if err := in.askAgain(ctx, a, rustfs); err != nil {
			return err
		}
	}
}

// removeFailed shows why the containers of a new installation did not start, and removes
// them and their volumes. rustfs means that RustFS is what failed.
func (in *installer) removeFailed(ctx context.Context, d docker, a *answers) (logs string, rustfs bool, err error) {
	logs = d.logs(ctx)
	if logs != "" {
		in.out.fail("The server did not start", logs)
	}
	// Asked while the containers are there.
	rustfs = a.S3.Kind == storageRustFS && d.rustfsFailed(ctx)
	// Only removes what this run made: the name was free, and no account was made.
	if err := d.down(ctx); err != nil {
		return "", false, fmt.Errorf("could not remove what did not start: %w", err)
	}
	return logs, rustfs, nil
}

// askAgain asks for the storage again if RustFS failed, or else for the database.
func (in *installer) askAgain(ctx context.Context, a *answers, rustfs bool) error {
	if !rustfs {
		return in.ask.database(ctx, a, databaseProblem(a.DB))
	}
	return in.ask.storage(ctx, a, "RustFS, which keeps the books, did not start; its logs are above")
}

// notTheDatabase returns why the containers did not start, if it is clear that the
// database is not the reason.
func (in *installer) notTheDatabase(a *answers, logs string, upError error) error {
	// What did not start is removed, so only another program can hold the port.
	if err := in.portFree(a.Port); err != nil {
		in.hint = ""
		return fmt.Errorf("the server cannot use port %s, %w: change MUSEION_PORT in %s/.env and run the"+
			" installer again with that folder", a.Port, err, a.Dir)
	}
	if logs == "" {
		// The hint stays: a next run tries these files again.
		return fmt.Errorf("the image could not be downloaded or the containers could not be created,"+
			" see docker's message above: %w", upError)
	}
	return nil
}

// databaseProblem says why the database is asked again.
func databaseProblem(db database) string {
	problem := "the server did not start; its logs are above"
	if db.External {
		problem += ". The database server must accept connections from Docker containers, not only on 127.0.0.1"
	}
	if db.External && isLoopback(db.Host) {
		problem += ". With rootless Docker, give this computer's network address instead of " + db.Host
	}
	return problem
}

func (in *installer) write(a answers, g generated) error {
	if err := writeFiles(in.opts.Compose, a, g); err != nil {
		return fmt.Errorf("could not write the files: %w", err)
	}
	if !a.Proxy {
		return nil
	}
	if err := setEnv(a.Dir, map[string]string{proxyKey: proxyPending}); err != nil {
		return fmt.Errorf("could not write .env: %w", err)
	}
	return nil
}

// trustProxy makes the server believe the client address that the proxy sends. The
// proxy reaches it through the gateway of its docker network. written is what the
// installer put in TRUSTED_PROXIES before, or proxyPending.
func (in *installer) trustProxy(ctx context.Context, d docker, written string) error {
	gateway, err := d.gateway(ctx)
	if err != nil {
		return fmt.Errorf("could not set up the proxy: %w", err)
	}
	addr, err := netip.ParseAddr(gateway)
	if err != nil {
		return fmt.Errorf("could not set up the proxy: %w", err)
	}
	trusted := netip.PrefixFrom(addr, addr.BitLen()).String()
	if trusted == written {
		return nil
	}
	if err := in.restartWith(ctx, d, map[string]string{"TRUSTED_PROXIES": trusted, proxyKey: trusted}); err != nil {
		return fmt.Errorf("could not set up the proxy: %w", err)
	}
	in.out.step("The server trusts the proxy on this machine")
	return nil
}

// restartWith changes .env and recreates the containers that it changes.
func (in *installer) restartWith(ctx context.Context, d docker, env map[string]string) error {
	if err := setEnv(d.dir, env); err != nil {
		return fmt.Errorf("could not write .env: %w", err)
	}
	return in.restart(ctx, d)
}

// restart recreates the containers that the files have changed.
func (in *installer) restart(ctx context.Context, d docker, flags ...string) error {
	in.out.busy("Starting the server")
	if err := d.up(ctx, flags...); err != nil {
		if ctx.Err() == nil {
			in.out.fail("The server did not start again", d.logs(ctx))
		}
		return fmt.Errorf("the server did not start again: %w", err)
	}
	return nil
}

// register makes the first account, asking again while the server refuses its values.
func (in *installer) register(ctx context.Context, c *client, a *answers, setupToken string) error {
	for {
		err := c.register(ctx, a.Account, setupToken)
		if err == nil {
			in.out.step("Your account is made")
			return nil
		}
		refused, ok := errors.AsType[*apiError](err)
		if !ok || refused.Status != http.StatusBadRequest && refused.Status != http.StatusConflict {
			return fmt.Errorf("could not make the account: %w", err)
		}
		if err := in.ask.account(ctx, a, refused.Message); err != nil {
			return err
		}
	}
}

// storeOnS3 logs in and makes the server keep the books in object storage. The user may
// switch that off after a refusal: problem is why. running is the storage that the
// containers are set up for, or nil if that is not known.
func (in *installer) storeOnS3(ctx context.Context, d docker, c *client, a *answers, running *s3) (problem string, err error) {
	in.hint = fmt.Sprintf(hintNoS3, a.Dir) + inSettings(a.S3)
	token, err := c.login(ctx, a.Account)
	if err != nil {
		return "", fmt.Errorf("the object storage is not set up: could not log in: %w", err)
	}
	// Best effort: the session expires by itself. Also after Ctrl-C.
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), logoutTimeout)
		defer cancel()
		_ = c.logout(ctx, token)
	}()
	problem, err = in.tryS3(ctx, d, c, token, a, running)
	if err != nil {
		return "", fmt.Errorf("the object storage is not set up: %w", err)
	}
	return problem, nil
}

// tryS3 asks for the storage again while the server refuses it.
func (in *installer) tryS3(ctx context.Context, d docker, c *client, token string, a *answers, running *s3) (problem string, err error) {
	for {
		in.hint = fmt.Sprintf(hintNoS3, a.Dir) + inSettings(a.S3)
		if running, err = in.giveStorage(ctx, d, running, a.S3); err != nil {
			return "", err
		}
		if !a.S3.enabled() {
			return problem, markS3(a.Dir, s3Done)
		}
		err := c.useS3(ctx, token, a.S3)
		if err == nil {
			in.out.step("The books are stored in object storage")
			return "", markS3(a.Dir, s3Done)
		}
		refused, ok := errors.AsType[*apiError](err)
		if !ok {
			return "", err
		}
		problem = refusalText(a.S3, refused.Message)
		if err := in.ask.storage(ctx, a, problem); err != nil {
			return "", err
		}
	}
}

// refusalText is why the server refused the storage s, in the words of the user: without
// keys, and with the endpoint as they typed it.
func refusalText(s s3, message string) string {
	for _, key := range []string{s.AccessKey, s.SecretKey} {
		if key != "" {
			message = strings.ReplaceAll(message, key, "***")
		}
	}
	if s.serverEndpoint() == s.Endpoint {
		return message
	}
	message = strings.ReplaceAll(message, s.serverEndpoint(), s.Endpoint)
	if u, err := url.Parse(s.Endpoint); err == nil {
		message = strings.ReplaceAll(message, hostAlias, u.Hostname())
	}
	return message + ". The object storage at " + s.Endpoint + " must accept connections from Docker containers," +
		" not only on 127.0.0.1; with rootless Docker, give this computer's network address instead"
}

// inSettings is what to give in Settings in the web app to set up s by hand, or "".
func inSettings(s s3) string {
	if !s.enabled() {
		return ""
	}
	text := ". There, give the bucket " + s.Bucket
	if s.Region != "" {
		text += ", the region " + s.Region
	}
	if s.Prefix != "" {
		text += ", the folder " + s.Prefix
	}
	if s.Endpoint != "" {
		text += ", the endpoint " + s.Endpoint
		if s.serverEndpoint() != s.Endpoint {
			text += " (written as " + s.serverEndpoint() + ", as the server runs in Docker)"
		}
	}
	if s.PathStyle {
		text += ", with path-style addresses"
	}
	return text
}

// markS3 records in .env whether the storage that the user chose still has to be set up.
func markS3(dir, state string) error {
	if err := setEnv(dir, map[string]string{s3Key: state}); err != nil {
		return fmt.Errorf("could not write .env: %w", err)
	}
	return nil
}

// sameContainers reports whether the containers for a are also those for b. The bucket
// and endpoint are not theirs: the server gets those from the API.
func sameContainers(a, b s3) bool {
	return (a.Kind == storageRustFS) == (b.Kind == storageRustFS) &&
		a.AccessKey == b.AccessKey && a.SecretKey == b.SecretKey && a.Region == b.Region
}

// giveStorage restarts the containers if they are not set up for want, and returns the
// storage that they are then set up for. The server takes the keys from its
// environment only.
func (in *installer) giveStorage(ctx context.Context, d docker, running *s3, want s3) (*s3, error) {
	if running != nil && sameContainers(*running, want) {
		return running, nil
	}
	if err := applyStorage(ctx, in.opts.Compose, d, want, in.dataUser); err != nil {
		return nil, fmt.Errorf("could not write the files: %w", err)
	}
	// Without RustFS in the files, its containers have to go.
	if err := in.restart(ctx, d, "--remove-orphans"); err != nil {
		return nil, err
	}
	// Nothing was stored in it: the server did not use it yet. On a continued run it is not
	// known what the volume has, or whether a renamed folder gives its name.
	if in.fresh && running != nil && running.Kind == storageRustFS && want.Kind != storageRustFS {
		d.removeRustFSVolume(ctx)
	}
	return &want, nil
}

// installedRustFS is the RustFS that the installation of d runs, to offer it again, or
// no storage.
func installedRustFS(ctx context.Context, d docker) (s3, error) {
	env, err := d.envValues(ctx, "COMPOSE_FILE", "COMPOSE_PATH_SEPARATOR", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY")
	if err != nil {
		return s3{}, err
	}
	files := strings.Split(env["COMPOSE_FILE"], pathSeparator(env["COMPOSE_PATH_SEPARATOR"]))
	if !slices.ContainsFunc(files, entryNames(d.dir, rustfsFile)) {
		return s3{}, nil
	}
	s := newS3(storageRustFS)
	s.AccessKey, s.SecretKey = env["AWS_ACCESS_KEY_ID"], env["AWS_SECRET_ACCESS_KEY"]
	return s, nil
}

// resume continues the installation in a.Dir. The settings are in its files; only what
// the server does not have yet is asked.
func (in *installer) resume(ctx context.Context, d docker, a *answers) error {
	in.out.step("Found an installation in " + a.Dir)
	config, err := d.config(ctx)
	if err != nil {
		return in.explain(ctx, d, fmt.Errorf("%w in %s; nothing was changed", err, d.dir), in.ask.confirmShowConfig)
	}
	// Before up, which would recreate the containers of that other installation.
	if err := checkOwnProject(ctx, d, config.project); err != nil {
		return err
	}
	if err := in.checkNoUpdate(ctx, d, config); err != nil {
		return err
	}
	// Before up, so that nothing has started if compose cannot tell them.
	env, err := d.envValues(ctx, "MUSEION_PORT", proxyKey, "TRUSTED_PROXIES", "SETUP_TOKEN", s3Key)
	if err != nil {
		return fmt.Errorf("%w; nothing was changed", err)
	}
	in.hint = fmt.Sprintf(hintBroken, a.Dir)
	in.out.busy("Starting the server")
	if err := d.up(ctx); err != nil {
		if ctx.Err() == nil {
			in.out.fail("The server did not start", d.logs(ctx))
		}
		return fmt.Errorf("the server did not start: %w", err)
	}
	in.hint = fmt.Sprintf(hintAgain, a.Dir)
	a.Port = cmp.Or(env["MUSEION_PORT"], defaultPort)
	written := env[proxyKey]
	a.Proxy = written != ""
	// The gateway may be another one now. What the user wrote by hand stays.
	if written == proxyPending || written != "" && written == env["TRUSTED_PROXIES"] {
		if err := in.trustProxy(ctx, d, written); err != nil {
			return err
		}
	}
	return in.finishSetup(ctx, d, a, env["SETUP_TOKEN"], env[s3Key] == s3Pending)
}

// explain returns failed, why the installation of d could not be read. If compose refused
// the files, it first asks whether to show why: that message can have a secret of .env, so
// it only goes to the screen, and never into an error.
func (in *installer) explain(ctx context.Context, d docker, failed error,
	ask func(ctx context.Context, dir string) (bool, error),
) error {
	if !errors.Is(failed, errConfig) {
		return failed
	}
	show, err := ask(ctx, d.dir)
	if err != nil {
		return err
	}
	if !show {
		return failed
	}
	_, err = d.run.output(ctx, d.dir, d.compose("config", "--quiet")...)
	switch {
	case ctx.Err() != nil:
		return ErrCancelled
	case err != nil:
		in.out.fail("docker compose config --quiet answered", err.Error())
	default:
		in.out.fail("docker compose config --quiet reported no error", "")
	}
	return failed
}

// checkNoUpdate refuses to continue what only an update can: an installation of an older
// version, and one whose update did not finish, which can have compose files of two versions.
// It reads both as an update does. Versions that cannot be compared are no reason to stop here.
func (in *installer) checkNoUpdate(ctx context.Context, d docker, config composeConfig) error {
	from := imageTag(config.images["server"])
	if older, err := isUpdate(d.dir, from, in.opts.Version); err == nil && older {
		return fmt.Errorf("%s has version %s, and this program is the newer %s; nothing was changed: to update it, with a"+
			" backup first, run museion update", d.dir, from, in.opts.Version)
	}
	unfinished, _, err := findUnfinished(ctx, d, config, from)
	if err != nil {
		return fmt.Errorf("only museion update can finish an update that stopped halfway, so the installation does not"+
			" go on: %w", err)
	}
	if len(unfinished) > 0 {
		last := unfinished[0]
		return fmt.Errorf("the update of %s from version %s to %s did not finish; nothing was changed: to finish it, run"+
			" museion update with the program of version %s or a newer one", d.dir, last.From, last.To, last.To)
	}
	return nil
}

// checkOwnProject refuses to go on if the containers of the project were made from
// another folder.
func checkOwnProject(ctx context.Context, d docker, name string) error {
	other, err := projectElsewhere(ctx, d, name)
	if err != nil || other == "" {
		return err
	}
	return fmt.Errorf("docker already runs a project named %q from %s, so nothing was changed: run the installer on"+
		" that folder, or install in a folder with another name", name, other)
}

// projectElsewhere is the other folder that the containers of the project were made from,
// or "". If that folder is gone, it is this one, renamed or moved.
func projectElsewhere(ctx context.Context, d docker, name string) (string, error) {
	file, found, err := d.project(ctx, name)
	if err != nil || !found {
		return "", err
	}
	other := filepath.Dir(file)
	theirs, err := os.Stat(other)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || err == nil && !theirs.IsDir() {
		return "", nil
	}
	if err == nil {
		var ours fs.FileInfo
		if ours, err = os.Stat(d.dir); err == nil && os.SameFile(ours, theirs) {
			return "", nil
		}
	}
	return other, nil
}

// finishSetup makes the account of a continued installation, if it has none. s3Wanted
// means that object storage was chosen and not set up.
func (in *installer) finishSetup(ctx context.Context, d docker, a *answers, setupToken string, s3Wanted bool) error {
	c := in.newClient(a.Port)
	needed, err := needsAccount(ctx, c)
	if err != nil {
		return err
	}
	var problem string
	switch {
	case needed:
		if problem, err = in.lateSetup(ctx, d, c, a, setupToken, s3Wanted); err != nil {
			return err
		}
	case s3Wanted:
		problem = "it was chosen, but the installer did not finish it, and may have been set up since"
	}
	in.out.done(*a, problem)
	return nil
}

// lateSetup makes the account and asks about the storage, as nothing but the files of
// RustFS says what the user wants.
func (in *installer) lateSetup(ctx context.Context, d docker, c *client, a *answers, setupToken string, s3Wanted bool) (s3Problem string, err error) {
	if err := in.ask.account(ctx, a, ""); err != nil {
		return "", err
	}
	if err := in.register(ctx, c, a, setupToken); err != nil {
		return "", err
	}
	in.hint = fmt.Sprintf(hintNoS3, a.Dir)
	if a.S3, err = installedRustFS(ctx, d); err != nil {
		return "", err
	}
	if err := in.ask.storage(ctx, a, ""); err != nil {
		return "", err
	}
	if !a.S3.enabled() {
		return "", in.dropStorage(ctx, d, s3Wanted)
	}
	if err := markS3(a.Dir, s3Pending); err != nil {
		return "", err
	}
	return in.storeOnS3(ctx, d, c, a, nil)
}

// dropStorage removes the keys and RustFS of a storage that was chosen, if one was, and
// is not wanted any more.
func (in *installer) dropStorage(ctx context.Context, d docker, wanted bool) error {
	if !wanted {
		return nil
	}
	if _, err := in.giveStorage(ctx, d, nil, s3{}); err != nil {
		return err
	}
	return markS3(d.dir, s3Done)
}
