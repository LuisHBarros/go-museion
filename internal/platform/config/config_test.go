package config

import (
	"os"
	"path/filepath"
	"testing"
)

// chdirWith moves the test to a temp folder holding only these files.
func chdirWith(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// setPort sets PORT for this test, or unsets it if port is empty.
func setPort(t *testing.T, port string) {
	t.Helper()
	t.Setenv("PORT", port) // also restores PORT after the test
	if port == "" {
		if err := os.Unsetenv("PORT"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadEnvFile(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		env   string // PORT in the environment; empty means unset
		want  string
	}{
		{"uses .env.example without .env", map[string]string{".env.example": "PORT=2"}, "", "2"},
		{"ignores .env.example with .env", map[string]string{".env": "PORT=1", ".env.example": "PORT=2"}, "", "1"},
		{"environment wins over the file", map[string]string{".env.example": "PORT=2"}, "3", "3"},
		{"neither file", nil, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chdirWith(t, tt.files)
			setPort(t, tt.env)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Port != tt.want {
				t.Errorf("Port = %q, want %q", cfg.Port, tt.want)
			}
		})
	}
}

// A broken .env must be reported, not replaced by .env.example.
func TestLoadMalformedEnvFile(t *testing.T) {
	chdirWith(t, map[string]string{".env": `PORT="unterminated`, ".env.example": "CORS_ORIGINS="})
	if _, err := Load(); err == nil {
		t.Error("Load accepted a malformed .env")
	}
}
