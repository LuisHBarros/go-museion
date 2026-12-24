package settings

import (
	"errors"
	"strings"
	"testing"
	"time"

	settingsapi "go-museion/internal/modules/settings/api"
)

func ptr(n int64) *int64 { return &n }

func validServerOptions() SavedServerOptions {
	return SavedServerOptions{
		ServerName: "Museion", RegistrationMode: RegistrationClosed,
		SessionTTLHours: 3, LoginMaxAttempts: 5, LoginLockoutMinutes: 15, ComicMemoryMB: 200,
	}
}

func TestServerOptionsValidate(t *testing.T) {
	tests := []struct {
		name   string
		change func(*SavedServerOptions)
		field  string // "" for valid
	}{
		{"defaults", func(*SavedServerOptions) {}, ""},
		{"all set", func(s *SavedServerOptions) {
			s.RegistrationMode, s.UploadMaxMB, s.ScanIntervalMinutes = RegistrationOpen, ptr(512), ptr(60)
		}, ""},
		{"limits", func(s *SavedServerOptions) {
			s.ServerName = strings.Repeat("é", MaxServerNameLength)
			s.UploadMaxMB, s.ScanIntervalMinutes = ptr(1024), ptr(MaxScanIntervalMinutes)
			s.SessionTTLHours, s.LoginMaxAttempts, s.LoginLockoutMinutes = 720, 50, 1440
			s.CleanupIntervalHours, s.ComicMemoryMB = 720, 4096
		}, ""},
		{"lower limits", func(s *SavedServerOptions) {
			s.UploadMaxMB, s.ScanIntervalMinutes = ptr(1), ptr(MinScanIntervalMinutes)
			s.SessionTTLHours, s.LoginMaxAttempts, s.LoginLockoutMinutes, s.ComicMemoryMB = 1, 3, 1, 50
		}, ""},
		{"scans off", func(s *SavedServerOptions) { s.ScanIntervalMinutes = ptr(0) }, ""},
		{"no name", func(s *SavedServerOptions) { s.ServerName = "" }, "server_name"},
		{"long name", func(s *SavedServerOptions) { s.ServerName = strings.Repeat("a", 61) }, "server_name"},
		{"control in name", func(s *SavedServerOptions) { s.ServerName = "a\nb" }, "server_name"},
		{"mode", func(s *SavedServerOptions) { s.RegistrationMode = "invite" }, "registration_mode"},
		{"no mode", func(s *SavedServerOptions) { s.RegistrationMode = "" }, "registration_mode"},
		{"upload 0", func(s *SavedServerOptions) { s.UploadMaxMB = ptr(0) }, "upload_max_mb"},
		{"upload above ceiling", func(s *SavedServerOptions) { s.UploadMaxMB = ptr(1025) }, "upload_max_mb"},
		{"scan 14", func(s *SavedServerOptions) { s.ScanIntervalMinutes = ptr(14) }, "scan_interval_minutes"},
		{"scan negative", func(s *SavedServerOptions) { s.ScanIntervalMinutes = ptr(-1) }, "scan_interval_minutes"},
		{"scan too long", func(s *SavedServerOptions) { s.ScanIntervalMinutes = ptr(10081) }, "scan_interval_minutes"},
		{"ttl 0", func(s *SavedServerOptions) { s.SessionTTLHours = 0 }, "session_ttl_hours"},
		{"ttl 721", func(s *SavedServerOptions) { s.SessionTTLHours = 721 }, "session_ttl_hours"},
		{"attempts 2", func(s *SavedServerOptions) { s.LoginMaxAttempts = 2 }, "login_max_attempts"},
		{"attempts 51", func(s *SavedServerOptions) { s.LoginMaxAttempts = 51 }, "login_max_attempts"},
		{"lockout 0", func(s *SavedServerOptions) { s.LoginLockoutMinutes = 0 }, "login_lockout_minutes"},
		{"cleanup negative", func(s *SavedServerOptions) { s.CleanupIntervalHours = -1 }, "cleanup_interval_hours"},
		{"cleanup 721", func(s *SavedServerOptions) { s.CleanupIntervalHours = 721 }, "cleanup_interval_hours"},
		{"comic memory 49", func(s *SavedServerOptions) { s.ComicMemoryMB = 49 }, "comic_memory_mb"},
		{"comic memory 4097", func(s *SavedServerOptions) { s.ComicMemoryMB = 4097 }, "comic_memory_mb"},
		{"lockout 1441", func(s *SavedServerOptions) { s.LoginLockoutMinutes = 1441 }, "login_lockout_minutes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := validServerOptions()
			tt.change(&s)
			s.normalize()
			err := s.validate(1024)
			if tt.field == "" {
				if err != nil {
					t.Fatalf("validate = %v, want nil", err)
				}
				return
			}
			var inputErr *InputError
			if !errors.As(err, &inputErr) || inputErr.Field != tt.field {
				t.Fatalf("validate = %v, want an InputError on %s", err, tt.field)
			}
		})
	}
}

func TestServerOptionsNormalize(t *testing.T) {
	s := validServerOptions()
	s.ServerName, s.RegistrationMode = "  My library ", " open "
	s.normalize()
	if s.ServerName != "My library" || s.RegistrationMode != RegistrationOpen {
		t.Errorf("normalized = %q, %q", s.ServerName, s.RegistrationMode)
	}
}

func TestServerOptionsEffective(t *testing.T) {
	s := validServerOptions()
	env := EnvDefaults{UploadMaxMB: 200, ScanInterval: 6 * time.Hour}
	want := settingsapi.ServerOptions{
		ServerName: "Museion", UploadMaxBytes: 200 << 20, ScanInterval: 6 * time.Hour,
		SessionTTL: 3 * time.Hour, LoginMaxAttempts: 5, LoginLockout: 15 * time.Minute,
		ComicMemoryBytes: 200 << 20,
	}
	if got := s.effective(env); got != want {
		t.Errorf("from env = %+v, want %+v", got, want)
	}

	// No env: the built-in defaults.
	want.UploadMaxBytes, want.ScanInterval = DefaultUploadMaxMB<<20, 0
	if got := s.effective(EnvDefaults{}); got != want {
		t.Errorf("no env = %+v, want %+v", got, want)
	}

	// Saved values win.
	s.RegistrationMode, s.UploadMaxMB, s.ScanIntervalMinutes = RegistrationOpen, ptr(50), ptr(0)
	want.RegistrationOpen, want.UploadMaxBytes, want.ScanInterval = true, 50<<20, 0
	if got := s.effective(env); got != want {
		t.Errorf("saved = %+v, want %+v", got, want)
	}

	// UPLOAD_MAX_MB lowered below a value saved earlier: the ceiling wins.
	s.UploadMaxMB = ptr(1024)
	want.UploadMaxBytes = 200 << 20
	if got := s.effective(env); got != want {
		t.Errorf("saved above the ceiling = %+v, want %+v", got, want)
	}
}
