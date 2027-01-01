package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Docker Compose 5.8.1 reads each of these as K with the value old, tried with
// `docker compose config`.
var envForms = []string{
	"K=old",
	"export K=old",
	"export   K=old",
	"export\tK=old",
	"export\rK=old",
	"  K=old",
	"\tK=old",
	"\u00a0K=old",
	"\u3000K=old",
	"K =old",
	"K = old",
	"K\t=old",
	"K\v=old",
	"K\u00a0=old",
	"K: old",
	"K:old",
	"K :old",
	"export K: old",
	"  export K = old",
	"K=old\r",
	"export K: old\r",
}

// These do not set K.
var otherLines = []string{
	envMarker,
	"",
	"# K=1",
	"  # export K: 1",
	"K_OTHER=1",
	"export K_OTHER: 1",
	"OTHER=K=1",
	"OTHER: K: 1",
	"exportK=1",
	"export\vK=1",
	"k=1",
	"K",
	"K ",
	"export K",
	"CRLF=1\r",
}

func TestSetEnvReplacesEveryForm(t *testing.T) {
	others := strings.Join(otherLines, "\n") + "\n"
	for _, form := range envForms {
		for name, tc := range map[string]struct{ before, want string }{
			"alone":             {others + form + "\n", others + "K=new\n"},
			"before a bare one": {form + "\n" + others + "K=old\n", "K=new\n" + others},
			"after a bare one":  {"K=old\n" + others + form + "\n", "K=new\n" + others},
		} {
			t.Run(form+" "+name, func(t *testing.T) {
				writesK(t, tc.before, tc.want)
			})
		}
	}
}

// writesK sets K to new twice in a .env with before, which must give want both times.
func writesK(t *testing.T, before, want string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, envFile)
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := setEnv(dir, map[string]string{"K": "new"}); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, path); got != want {
			t.Fatalf(".env = %q, want %q", got, want)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode())
	}
}
