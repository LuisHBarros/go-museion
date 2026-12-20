package config

import (
	"os"
	"path/filepath"
	"testing"
)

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
			dir := t.TempDir()
			t.Chdir(dir)
			for name, body := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PORT", tt.env) // also restores PORT after the test
			if tt.env == "" {
				if err := os.Unsetenv("PORT"); err != nil {
					t.Fatal(err)
				}
			}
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
	dir := t.TempDir()
	t.Chdir(dir)
	for name, body := range map[string]string{".env": `PORT="unterminated`, ".env.example": "CORS_ORIGINS="} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Load(); err == nil {
		t.Error("Load accepted a malformed .env")
	}
}
