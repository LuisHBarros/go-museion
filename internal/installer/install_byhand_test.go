package installer

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// editByHand replaces the bare line of key, as the installer wrote it, by line.
func (b *bench) editByHand(t *testing.T, key, line string) {
	t.Helper()
	path := filepath.Join(b.dir, envFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	kept := slices.DeleteFunc(strings.SplitAfter(string(data), "\n"), func(l string) bool {
		return strings.HasPrefix(l, key+"=")
	})
	if err := os.WriteFile(path, []byte(strings.Join(kept, "")+line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// effective is the value of key as compose reads .env.
func (b *bench) effective(t *testing.T, key string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(b.dir, envFile))
	if err != nil {
		t.Fatal(err)
	}
	return lastValue(string(data), key)
}

// The values that TestContinueReadsValuesWrittenByHand writes.
const (
	handFiles  = "compose.yaml:compose.postgres.yaml:compose.rustfs.yaml"
	handToken  = "HANDTOKEN234567"
	handKey    = "HANDKEY234567"
	handSecret = "HANDSECRET234567"
)

// A continued installation goes by what compose reads, also in a line that was edited.
func TestContinueReadsValuesWrittenByHand(t *testing.T) {
	for form, name := range byHandLines("KEY", "value") {
		// The name is in the folder of the test, which docker gets: not with the "${OTHER}"
		// that noSecrets takes for the token.
		t.Run(strings.ReplaceAll(name, "$", ""), func(t *testing.T) { continueByHand(t, form) })
	}
}

// continueByHand continues an installation without an account, with every value that the
// installer reads written in the form of byHandLines that has the index form.
func continueByHand(t *testing.T, form int) {
	b := newBench(t)
	if err := generatedRustFS(&b.answers); err != nil {
		t.Fatal(err)
	}
	b.existing(t)
	for name, value := range map[string]string{
		"COMPOSE_FILE": handFiles, "MUSEION_PORT": b.answers.Port, "SETUP_TOKEN": handToken,
		"AWS_ACCESS_KEY_ID": handKey, "AWS_SECRET_ACCESS_KEY": handSecret,
		proxyKey: "172.19.0.1/32", "TRUSTED_PROXIES": "172.19.0.1/32",
	} {
		b.editByHand(t, name, byHandLines(name, value)[form])
	}
	b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
	var offered s3
	b.ask.script["storage"] = []step{func(a *answers) error { offered = a.S3; return nil }}

	if err := b.run(t); err != nil {
		t.Fatal(err)
	}

	// To start, for the proxy and for the storage.
	b.wants(t, "compose up -d", 3, "POST /auth/register", 1)
	if got := b.server.bodies[1]["setup_token"]; got != handToken {
		t.Errorf("registered with the token %q", got)
	}
	if offered.AccessKey != handKey || offered.SecretKey != handSecret {
		t.Errorf("offered the keys %q %q", offered.AccessKey, offered.SecretKey)
	}
	b.wantsEffective(t, map[string]string{
		"COMPOSE_FILE": handFiles, "AWS_ACCESS_KEY_ID": handKey, "AWS_SECRET_ACCESS_KEY": handSecret,
	})
}

func (b *bench) wantsEffective(t *testing.T, values map[string]string) {
	t.Helper()
	for name, want := range values {
		if got := b.effective(t, name); got != want {
			t.Errorf("%s=%q, want %q", name, got, want)
		}
	}
}

// Compose prints a $ as $$, which is not part of the key.
func TestContinueReadsADollarWrittenByHand(t *testing.T) {
	for name, line := range map[string]string{
		"single quotes": `AWS_SECRET_ACCESS_KEY='HAND$SECRET'`,
		"escaped":       `AWS_SECRET_ACCESS_KEY="HAND\$SECRET"`,
		"doubled":       `AWS_SECRET_ACCESS_KEY=HAND$$SECRET`,
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			if err := generatedRustFS(&b.answers); err != nil {
				t.Fatal(err)
			}
			b.existing(t)
			b.editByHand(t, "AWS_SECRET_ACCESS_KEY", line)
			b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
			var offered s3
			b.ask.script["storage"] = []step{func(a *answers) error { offered = a.S3; return nil }}
			if err := b.run(t); err != nil {
				t.Fatal(err)
			}
			if offered.SecretKey != "HAND$SECRET" {
				t.Errorf("offered the secret key %q", offered.SecretKey)
			}
			b.wantsEffective(t, map[string]string{"AWS_SECRET_ACCESS_KEY": "HAND$SECRET"})
		})
	}
}

// The database file stays when a storage is chosen.
func TestContinueKeepsTheFilesWrittenByHand(t *testing.T) {
	const listed = "compose.yaml:compose.postgres.yaml"
	for _, line := range byHandLines("COMPOSE_FILE", listed) {
		t.Run(line, func(t *testing.T) {
			b := newBench(t)
			b.existing(t)
			b.editByHand(t, "COMPOSE_FILE", line)
			b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
			b.ask.script["storage"] = []step{generatedRustFS}
			if err := b.run(t); err != nil {
				t.Fatal(err)
			}
			if got := b.effective(t, "COMPOSE_FILE"); got != listed+":"+rustfsFile {
				t.Errorf("COMPOSE_FILE=%q", got)
			}
		})
	}
}

func TestContinueKeepsTheSeparatorOfTheFiles(t *testing.T) {
	b := newBench(t)
	b.existing(t)
	b.editByHand(t, "COMPOSE_FILE", "COMPOSE_PATH_SEPARATOR=';'\nCOMPOSE_FILE='compose.yaml;compose.postgres.yaml'")
	b.ask.script["account"] = []step{func(a *answers) error { a.Account = b.answers.Account; return nil }}
	b.ask.script["storage"] = []step{generatedRustFS}
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	const want = "compose.yaml;compose.postgres.yaml;compose.rustfs.yaml"
	if got := b.effective(t, "COMPOSE_FILE"); got != want {
		t.Errorf("COMPOSE_FILE=%q, want %q", got, want)
	}
	s, err := installedRustFS(t.Context(), envDocker(b.dir))
	if err != nil || s.Kind != storageRustFS {
		t.Errorf("RustFS is not found in the list: %q, %v", s.Kind, err)
	}
}

func TestContinueReadsTheS3MarkerWrittenByHand(t *testing.T) {
	for _, line := range byHandLines(s3Key, s3Pending) {
		t.Run(line, func(t *testing.T) {
			b := newBench(t)
			b.existing(t)
			b.server.needsSetup = false
			b.editByHand(t, s3Key, line)
			if err := b.run(t); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(b.out.String(), "did not finish") {
				t.Errorf("the output does not say that S3 is not set up:\n%s", b.out)
			}
		})
	}
}

// Compose 2.17 has the project only in its YAML.
func TestContinueWithoutAProjectInTheJSON(t *testing.T) {
	b := newBench(t)
	b.docker.files.old = true
	b.existing(t)
	b.server.needsSetup = false
	if err := b.run(t); err != nil {
		t.Fatal(err)
	}
	b.wants(t, "compose up -d", 1, "GET /setup", 1)

	b.addToEnv(t, "export COMPOSE_PROJECT_NAME=before")
	b.docker.outputs["compose ls"] = composeLS(t, "before", projectCases()[0].file(t, b))
	b.ask.script["folder"] = []step{func(a *answers) error { a.Dir = b.dir; return nil }}
	if err := b.run(t); err == nil || !strings.Contains(err.Error(), `"before"`) {
		t.Errorf("run = %v, want a refusal", err)
	}
	b.wants(t, "compose up -d", 1, "GET /setup", 1)
}

// The folder that compose is asked in is one of this run, and goes also after an error.
// That of an update, which can be running, stays.
func TestContinueRemovesItsFolder(t *testing.T) {
	for name, failing := range map[string]bool{"read": false, "compose fails": true} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.existing(t)
			b.server.needsSetup = false
			other := filepath.Join(b.dir, testStagingName, "file")
			if err := errors.Join(os.Mkdir(filepath.Dir(other), 0o700), os.WriteFile(other, []byte("x"), 0o600)); err != nil {
				t.Fatal(err)
			}
			if failing {
				b.docker.errors["compose --project-directory"] = errors.New("SETUPTOKEN234567")
			}
			wantsReadOrRefused(t, b.run(t), failing)
			if ups := b.docker.count("compose up -d"); (ups == 0) != failing {
				t.Errorf("%d ups", ups)
			}
			b.wantsOnlyTheUpdateFolder(t, other)
		})
	}
}

// wantsReadOrRefused fails unless err is nil, or, if compose failed, says that nothing was
// changed without the message of compose.
func wantsReadOrRefused(t *testing.T, err error, failing bool) {
	t.Helper()
	if failing && (err == nil || !strings.Contains(err.Error(), "nothing was changed")) {
		t.Errorf("run = %v, want that nothing was changed", err)
	}
	if (err != nil) != failing || err != nil && strings.Contains(err.Error(), "SETUPTOKEN") {
		t.Errorf("run = %v", err)
	}
}

// wantsOnlyTheUpdateFolder fails unless compose was asked in a folder in the installation
// folder that is gone, and the file other, of an update, is as it was.
func (b *bench) wantsOnlyTheUpdateFolder(t *testing.T, other string) {
	t.Helper()
	if !strings.Contains(strings.Join(b.docker.calls, "\n"), "-f "+filepath.Join(b.dir, ".museion-read-")) {
		t.Errorf("compose was not asked in the installation folder: %v", b.docker.calls)
	}
	left, err := filepath.Glob(filepath.Join(b.dir, ".museion-*"))
	if err != nil || len(left) != 1 || left[0] != filepath.Dir(other) {
		t.Errorf("left %v, %v", left, err)
	}
	if got := readFile(t, other); got != "x" {
		t.Errorf("the file of the update has %q", got)
	}
}

func TestContinueWithoutRoomForItsFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may do anything")
	}
	b := newBench(t)
	b.existing(t)
	if err := os.Chmod(b.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(b.dir, 0o700) }) // for the removal of the test folder
	err := b.run(t)
	for _, want := range []string{"could not make a temporary folder in " + b.dir, "nothing was changed"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("run = %v, want %q in it", err, want)
		}
	}
	b.wants(t, "compose up -d", 0, "GET /setup", 0)
}
