// Package config reads the server's settings from environment variables and an
// optional .env file, or .env.example when there is no .env.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/joho/godotenv"

	"go-museion/internal/platform/db"
)

// Defaults of the ingest settings, and the limits that catch typos in them and a
// setup token that is easy to guess.
const (
	defaultPort        = "8000"
	defaultDataDir     = "./data"
	defaultUploadMaxMB = 1024
	maxUploadMaxMB     = 1 << 20 // 1 TiB
	minScanInterval    = time.Minute
	minSetupToken      = 16 // characters
)

// Config holds the settings as they were read: except for the ingest settings, the trusted
// proxies and the setup token, nothing is validated, and except for the ingest settings and
// the port, no defaults are applied, so an unset variable is an
// empty field. Port is the HTTP port. The DB fields are described in db.Options;
// for SQLite, DBName is the file path and the host, port, user and password are
// not used.
type Config struct {
	Port       string
	DBDriver   string
	DBPort     string
	DBHost     string
	DBName     string
	DBUser     string
	DBPassword string
	// CORSOrigins are the browser origins allowed to call the API,
	// from the comma-separated CORS_ORIGINS. Empty disables CORS.
	CORSOrigins    []string
	TrustedProxies []netip.Prefix
	// SetupToken is what the first account needs to register. If it is empty, the
	// server makes one.
	SetupToken string
	// DataDir is the folder for stored books, covers and temporary files.
	DataDir string
	// UploadMaxMB is the maximum size of one book file, in MiB.
	UploadMaxMB int64
	// LibraryPaths are the folders to scan for books. They are only read.
	LibraryPaths []string
	// ScanInterval is the time between scans of LibraryPaths; 0 disables them.
	ScanInterval time.Duration
	// LogJSON and LogLevel are how the server logs.
	LogJSON  bool
	LogLevel slog.Level
	// MetricsAddr is where GET /metrics listens, apart from the API, such as ":9090".
	// Empty turns it off.
	MetricsAddr string
}

// DBOptions returns the settings that db.Open needs.
func (c Config) DBOptions() db.Options {
	return db.Options{
		Driver:   c.DBDriver,
		Host:     c.DBHost,
		Port:     c.DBPort,
		Name:     c.DBName,
		User:     c.DBUser,
		Password: c.DBPassword,
	}
}

// Load reads the settings from PORT, the DB_ variables, CORS_ORIGINS,
// TRUSTED_PROXIES, SETUP_TOKEN, DATA_DIR,
// UPLOAD_MAX_MB, LIBRARY_PATHS, SCAN_INTERVAL, LOG_FORMAT, LOG_LEVEL and METRICS_ADDR, after loading .env from the
// working directory, or .env.example if there is no .env. Variables already set in
// the environment win over the file. Having neither file is fine; an unreadable or
// malformed one is an error, and so is an UPLOAD_MAX_MB, SCAN_INTERVAL, LOG_FORMAT or LOG_LEVEL that is
// not valid, or a SETUP_TOKEN that is too short.
func Load() (Config, error) {
	err := godotenv.Load(".env")
	if errors.Is(err, os.ErrNotExist) {
		if err = godotenv.Load(".env.example"); err == nil {
			slog.Info("no .env file, using .env.example")
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, err
	}

	uploadMaxMB, err := parseUploadMaxMB(os.Getenv("UPLOAD_MAX_MB"))
	if err != nil {
		return Config{}, err
	}
	scanInterval, err := parseScanInterval(os.Getenv("SCAN_INTERVAL"))
	if err != nil {
		return Config{}, err
	}
	logJSON, logLevel, err := parseLog(os.Getenv("LOG_FORMAT"), os.Getenv("LOG_LEVEL"))
	if err != nil {
		return Config{}, err
	}
	setupToken := os.Getenv("SETUP_TOKEN")
	if setupToken != "" && utf8.RuneCountInString(setupToken) < minSetupToken {
		return Config{}, fmt.Errorf("config: SETUP_TOKEN must have at least %d characters", minSetupToken)
	}
	var trusted []netip.Prefix
	for _, cidr := range splitList(os.Getenv("TRUSTED_PROXIES")) {
		p, err := netip.ParsePrefix(cidr)
		if err != nil {
			return Config{}, fmt.Errorf("TRUSTED_PROXIES: %w", err)
		}
		trusted = append(trusted, p)
	}
	return Config{
		TrustedProxies: trusted,
		Port:           cmp.Or(os.Getenv("PORT"), defaultPort),
		DBDriver:       os.Getenv("DB_DRIVER"),
		DBPort:         os.Getenv("DB_PORT"),
		DBHost:         os.Getenv("DB_HOST"),
		DBName:         os.Getenv("DB_NAME"),
		DBUser:         os.Getenv("DB_USER"),
		DBPassword:     os.Getenv("DB_PASSWORD"),
		CORSOrigins:    splitList(os.Getenv("CORS_ORIGINS")),
		SetupToken:     setupToken,
		DataDir:        cmp.Or(os.Getenv("DATA_DIR"), defaultDataDir),
		UploadMaxMB:    uploadMaxMB,
		LibraryPaths:   splitList(os.Getenv("LIBRARY_PATHS")),
		ScanInterval:   scanInterval,
		LogJSON:        logJSON,
		LogLevel:       logLevel,
		MetricsAddr:    os.Getenv("METRICS_ADDR"),
	}, nil
}

func parseUploadMaxMB(v string) (int64, error) {
	if v == "" {
		return defaultUploadMaxMB, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 || n > maxUploadMaxMB {
		return 0, fmt.Errorf("config: UPLOAD_MAX_MB is %q, want a number from 1 to %d", v, maxUploadMaxMB)
	}
	return n, nil
}

func parseScanInterval(v string) (time.Duration, error) {
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || (d != 0 && d < minScanInterval) {
		return 0, fmt.Errorf("config: SCAN_INTERVAL is %q, want 0 or a duration of at least %v, such as 6h", v, minScanInterval)
	}
	return d, nil
}

func parseLog(format, level string) (json bool, l slog.Level, err error) {
	switch format {
	case "", "text":
	case "json":
		json = true
	default:
		return false, 0, fmt.Errorf("config: LOG_FORMAT is %q, want text or json", format)
	}
	switch level {
	case "debug":
		l = slog.LevelDebug
	case "", "info":
		l = slog.LevelInfo
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		return false, 0, fmt.Errorf("config: LOG_LEVEL is %q, want debug, info, warn or error", level)
	}
	return json, l, nil
}

// splitList splits a comma-separated value, dropping empty entries.
func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
