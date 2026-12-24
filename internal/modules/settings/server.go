package settings

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	settingsapi "go-museion/internal/modules/settings/api"
	"go-museion/internal/platform/comic"
)

// The registration modes. Registration is always open while no user exists, so
// a fresh install can be set up.
const (
	RegistrationOpen   = "open"
	RegistrationClosed = "closed"
)

// Limits of the server options, those of the database CHECKs.
const (
	MaxServerNameLength     = 60 // characters
	MinScanIntervalMinutes  = 15 // or 0, for no scheduled scans
	MaxScanIntervalMinutes  = 7 * 24 * 60
	MinSessionTTLHours      = 1
	MaxSessionTTLHours      = 30 * 24
	MinLoginMaxAttempts     = 3
	MaxLoginMaxAttempts     = 50
	MinLoginLockoutMinutes  = 1
	MaxLoginLockoutMinutes  = 24 * 60
	MaxCleanupIntervalHours = 30 * 24                 // or 0, for no scheduled cleanups
	MinComicMemoryMB        = comic.MaxPageSize >> 20 // room for the largest page
	MaxComicMemoryMB        = 4096
	DefaultUploadMaxMB      = 1024 // when the environment has no UPLOAD_MAX_MB
)

// SavedServerOptions is the row of server_options as the sudo user saved it.
// A nil UploadMaxMB or ScanIntervalMinutes means "use the environment".
type SavedServerOptions struct {
	ServerName           string
	RegistrationMode     string // open | closed
	UploadMaxMB          *int64
	ScanIntervalMinutes  *int64 // 0 = scheduled scans off
	SessionTTLHours      int
	LoginMaxAttempts     int
	LoginLockoutMinutes  int
	CleanupIntervalHours int // 0 = scheduled cleanups off
	ComicMemoryMB        int
	UpdatedAt            time.Time
}

// EnvDefaults are the options read from the environment. They apply while the
// sudo user has saved no value of their own. UploadMaxMB is also the most the
// sudo user can set; 0 means DefaultUploadMaxMB.
type EnvDefaults struct {
	UploadMaxMB  int64         // UPLOAD_MAX_MB
	ScanInterval time.Duration // SCAN_INTERVAL; 0 = scheduled scans off
}

// uploadCeilingMB is the most upload_max_mb can be: the environment's value,
// else DefaultUploadMaxMB.
func (e EnvDefaults) uploadCeilingMB() int64 {
	if e.UploadMaxMB > 0 {
		return e.UploadMaxMB
	}
	return DefaultUploadMaxMB
}

// effectiveUploadMaxMB is the saved upload limit, else the environment's. The
// environment's value stays a ceiling: a value saved before UPLOAD_MAX_MB was
// lowered is cut down to it.
func (s *SavedServerOptions) effectiveUploadMaxMB(env EnvDefaults) int64 {
	if s.UploadMaxMB != nil {
		return min(*s.UploadMaxMB, env.uploadCeilingMB())
	}
	return env.uploadCeilingMB()
}

// effectiveScanInterval is the saved scan interval, else the environment's.
func (s *SavedServerOptions) effectiveScanInterval(env EnvDefaults) time.Duration {
	if s.ScanIntervalMinutes != nil {
		return time.Duration(*s.ScanIntervalMinutes) * time.Minute
	}
	return env.ScanInterval
}

// effective returns the options in effect with s saved.
func (s *SavedServerOptions) effective(env EnvDefaults) settingsapi.ServerOptions {
	return settingsapi.ServerOptions{
		ServerName:       s.ServerName,
		RegistrationOpen: s.RegistrationMode == RegistrationOpen,
		UploadMaxBytes:   s.effectiveUploadMaxMB(env) << 20,
		ScanInterval:     s.effectiveScanInterval(env),
		SessionTTL:       time.Duration(s.SessionTTLHours) * time.Hour,
		LoginMaxAttempts: s.LoginMaxAttempts,
		LoginLockout:     time.Duration(s.LoginLockoutMinutes) * time.Minute,
		CleanupInterval:  time.Duration(s.CleanupIntervalHours) * time.Hour,
		ComicMemoryBytes: int64(s.ComicMemoryMB) << 20,
	}
}

// normalize trims the spaces around the text fields.
func (s *SavedServerOptions) normalize() {
	s.ServerName = strings.TrimSpace(s.ServerName)
	s.RegistrationMode = strings.TrimSpace(s.RegistrationMode)
}

// validate returns an *InputError if s is not valid. s must be normalized.
// uploadCeilingMB is the most upload_max_mb can be.
func (s *SavedServerOptions) validate(uploadCeilingMB int64) error {
	switch {
	case s.ServerName == "":
		return &InputError{Field: "server_name", Reason: "is required"}
	case utf8.RuneCountInString(s.ServerName) > MaxServerNameLength:
		return tooLong("server_name", MaxServerNameLength)
	case strings.ContainsFunc(s.ServerName, unicode.IsControl):
		return &InputError{Field: "server_name", Reason: "must not have control characters"}
	case s.RegistrationMode != RegistrationOpen && s.RegistrationMode != RegistrationClosed:
		return &InputError{Field: "registration_mode", Reason: "must be open or closed"}
	case s.UploadMaxMB != nil && (*s.UploadMaxMB < 1 || *s.UploadMaxMB > uploadCeilingMB):
		return &InputError{
			Field: "upload_max_mb",
			Reason: "must be null or from 1 to " + strconv.FormatInt(uploadCeilingMB, 10) +
				", the ceiling set by UPLOAD_MAX_MB in the server's environment",
		}
	case s.ScanIntervalMinutes != nil && *s.ScanIntervalMinutes != 0 &&
		(*s.ScanIntervalMinutes < MinScanIntervalMinutes || *s.ScanIntervalMinutes > MaxScanIntervalMinutes):
		return &InputError{
			Field:  "scan_interval_minutes",
			Reason: "must be null, 0 or from " + strconv.Itoa(MinScanIntervalMinutes) + " to " + strconv.Itoa(MaxScanIntervalMinutes),
		}
	case s.SessionTTLHours < MinSessionTTLHours || s.SessionTTLHours > MaxSessionTTLHours:
		return outOfRange("session_ttl_hours", MinSessionTTLHours, MaxSessionTTLHours)
	case s.LoginMaxAttempts < MinLoginMaxAttempts || s.LoginMaxAttempts > MaxLoginMaxAttempts:
		return outOfRange("login_max_attempts", MinLoginMaxAttempts, MaxLoginMaxAttempts)
	case s.LoginLockoutMinutes < MinLoginLockoutMinutes || s.LoginLockoutMinutes > MaxLoginLockoutMinutes:
		return outOfRange("login_lockout_minutes", MinLoginLockoutMinutes, MaxLoginLockoutMinutes)
	case s.CleanupIntervalHours < 0 || s.CleanupIntervalHours > MaxCleanupIntervalHours:
		return outOfRange("cleanup_interval_hours", 0, MaxCleanupIntervalHours)
	case s.ComicMemoryMB < MinComicMemoryMB || s.ComicMemoryMB > MaxComicMemoryMB:
		return outOfRange("comic_memory_mb", MinComicMemoryMB, MaxComicMemoryMB)
	}
	return nil
}

func outOfRange(field string, lo, hi int) *InputError {
	return &InputError{Field: field, Reason: "must be from " + strconv.Itoa(lo) + " to " + strconv.Itoa(hi)}
}
