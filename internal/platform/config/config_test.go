package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
		{"neither file", nil, "", "8000"},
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

// setIngest sets the ingest variables for this test; those not in env are unset.
func setIngest(t *testing.T, env map[string]string) {
	t.Helper()
	for _, key := range []string{
		"DATA_DIR", "UPLOAD_MAX_MB", "LIBRARY_PATHS", "SCAN_INTERVAL",
		"UPLOAD_MAX_CONCURRENT", "MIN_FREE_DISK_MB", "LIBRARY_MAX_GB",
	} {
		t.Setenv(key, env[key])
	}
}

func TestLoadIngestSettings(t *testing.T) {
	tests := []struct {
		name      string
		env       map[string]string
		wantDir   string
		wantMB    int64
		wantPaths []string
		wantEvery time.Duration
	}{
		{"defaults", nil, "./data", 1024, nil, 0},
		{"all set", map[string]string{
			"DATA_DIR": "/srv/museion", "UPLOAD_MAX_MB": "20", "LIBRARY_PATHS": "/books, /comics,", "SCAN_INTERVAL": "6h",
		}, "/srv/museion", 20, []string{"/books", "/comics"}, 6 * time.Hour},
		{"scan explicitly off", map[string]string{"SCAN_INTERVAL": "0"}, "./data", 1024, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chdirWith(t, nil)
			setIngest(t, tt.env)
			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.DataDir != tt.wantDir || cfg.UploadMaxMB != tt.wantMB || cfg.ScanInterval != tt.wantEvery {
				t.Errorf("got %q, %d MB, every %v; want %q, %d MB, every %v",
					cfg.DataDir, cfg.UploadMaxMB, cfg.ScanInterval, tt.wantDir, tt.wantMB, tt.wantEvery)
			}
			if !slices.Equal(cfg.LibraryPaths, tt.wantPaths) {
				t.Errorf("LibraryPaths = %q, want %q", cfg.LibraryPaths, tt.wantPaths)
			}
		})
	}
}

func TestLoadLimits(t *testing.T) {
	check := func(uploads int, freeMB, libraryGB int64) {
		t.Helper()
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.UploadMaxConcurrent != uploads || cfg.MinFreeDiskMB != freeMB || cfg.LibraryMaxGB != libraryGB {
			t.Errorf("limits = %d, %d, %d; want %d, %d, %d",
				cfg.UploadMaxConcurrent, cfg.MinFreeDiskMB, cfg.LibraryMaxGB, uploads, freeMB, libraryGB)
		}
	}
	chdirWith(t, nil)
	setIngest(t, nil)
	check(2, 1024, 0)
	setIngest(t, map[string]string{"UPLOAD_MAX_CONCURRENT": "5", "MIN_FREE_DISK_MB": "0", "LIBRARY_MAX_GB": "200"})
	check(5, 0, 200)
}

func TestLoadRejectsBadIngestSettings(t *testing.T) {
	tests := []struct{ key, value string }{
		{"UPLOAD_MAX_MB", "lots"},
		{"UPLOAD_MAX_MB", "0"},
		{"UPLOAD_MAX_MB", "-5"},
		{"UPLOAD_MAX_MB", "9223372036854775807"}, // would overflow in bytes
		{"UPLOAD_MAX_CONCURRENT", "0"},
		{"MIN_FREE_DISK_MB", "-1"},
		{"LIBRARY_MAX_GB", "9223372036854775807"},
		{"SCAN_INTERVAL", "6"}, // no unit
		{"SCAN_INTERVAL", "-1h"},
		{"SCAN_INTERVAL", "1ms"}, // a typo that would scan without pause
	}
	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			chdirWith(t, nil)
			setIngest(t, map[string]string{tt.key: tt.value})
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tt.key) {
				t.Errorf("Load error = %v, want one that names %s", err, tt.key)
			}
		})
	}
}

func TestTrustedProxies(t *testing.T) {
	chdirWith(t, nil)
	t.Setenv("TRUSTED_PROXIES", "127.0.0.1/32, ::1/128")
	cfg, err := Load()
	if err != nil || len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[1].String() != "::1/128" {
		t.Fatal(cfg.TrustedProxies, err)
	}
	t.Setenv("TRUSTED_PROXIES", "invalid")
	if _, err := Load(); err == nil {
		t.Fatal("invalid proxy network accepted")
	}
}

func TestLoadSetupToken(t *testing.T) {
	for _, tt := range []struct {
		token string
		ok    bool
	}{
		{"", true}, // the server makes one
		{"0123456789abcdef", true},
		{"0123456789abcde", false},
		{"éééééééé", false}, // 16 bytes, but 8 characters
	} {
		chdirWith(t, nil)
		t.Setenv("SETUP_TOKEN", tt.token)
		cfg, err := Load()
		if (err == nil) != tt.ok || (tt.ok && cfg.SetupToken != tt.token) {
			t.Errorf("SETUP_TOKEN=%q: token %q, %v; want ok %v", tt.token, cfg.SetupToken, err, tt.ok)
		}
		if err != nil && strings.Contains(err.Error(), tt.token) {
			t.Errorf("the error shows the token: %v", err)
		}
	}
}

func TestLoadLog(t *testing.T) {
	chdirWith(t, nil)
	for _, tt := range []struct {
		format, level string
		json          bool
		want          slog.Level
		err           string
	}{
		{"", "", false, slog.LevelInfo, ""},
		{"text", "debug", false, slog.LevelDebug, ""},
		{"json", "warn", true, slog.LevelWarn, ""},
		{"json", "error", true, slog.LevelError, ""},
		{"xml", "", false, 0, "LOG_FORMAT"},
		{"", "loud", false, 0, "LOG_LEVEL"},
	} {
		t.Setenv("LOG_FORMAT", tt.format)
		t.Setenv("LOG_LEVEL", tt.level)
		cfg, err := Load()
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%q, %q: error %v, want one about %s", tt.format, tt.level, err, tt.err)
			}
			continue
		}
		if err != nil || cfg.LogJSON != tt.json || cfg.LogLevel != tt.want {
			t.Errorf("%q, %q: json %v, level %v, error %v", tt.format, tt.level, cfg.LogJSON, cfg.LogLevel, err)
		}
	}
}
