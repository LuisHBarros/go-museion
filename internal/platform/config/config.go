// Package config reads the server's settings from environment variables and an
// optional .env file, or .env.example when there is no .env.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/joho/godotenv"
)

// Defaults of the ingest settings, and the limits that catch typos in them and a
// setup token that is easy to guess.
const (
	defaultDataDir     = "./data"
	defaultUploadMaxMB = 1024
	maxUploadMaxMB     = 1 << 20 // 1 TiB
	defaultUploads     = 2
	maxUploads         = 1000
	defaultMinFreeMB   = 1024
	maxLibraryGB       = 1 << 20 // 1 PiB
	minScanInterval    = time.Minute
	minSetupToken      = 16 // characters
)

// Config holds the settings as they were read: except for the ingest settings, the trusted
// proxies and the setup token, nothing is validated and no defaults are applied, so an unset variable is an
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
	// UploadMaxConcurrent is how many uploads can run at once.
	UploadMaxConcurrent int
	// MinFreeDiskMB is the free space, in MiB, to keep on the disk of DataDir.
	MinFreeDiskMB int64
	// LibraryMaxGB is the maximum size of all books together, in GiB; 0 is no limit.
	LibraryMaxGB int64
	// LibraryPaths are the folders to scan for books. They are only read.
	LibraryPaths []string
	// ScanInterval is the time between scans of LibraryPaths; 0 disables them.
	ScanInterval time.Duration
}

// Load reads the settings from PORT, the DB_ variables, CORS_ORIGINS,
// TRUSTED_PROXIES, SETUP_TOKEN, DATA_DIR,
// UPLOAD_MAX_MB, UPLOAD_MAX_CONCURRENT, MIN_FREE_DISK_MB, LIBRARY_MAX_GB,
// LIBRARY_PATHS and SCAN_INTERVAL, after loading .env from the
// working directory, or .env.example if there is no .env. Variables already set in
// the environment win over the file. Having neither file is fine; an unreadable or
// malformed one is an error, and so is a number or SCAN_INTERVAL that is
// not valid, or a SETUP_TOKEN that is too short.
func Load() (Config, error) {
	err := godotenv.Load(".env")
	if errors.Is(err, os.ErrNotExist) {
		if err = godotenv.Load(".env.example"); err == nil {
			log.Println("no .env file, using .env.example")
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, err
	}

	uploadMaxMB, err := parseNumber("UPLOAD_MAX_MB", defaultUploadMaxMB, 1, maxUploadMaxMB)
	if err != nil {
		return Config{}, err
	}
	uploads, err := parseNumber("UPLOAD_MAX_CONCURRENT", defaultUploads, 1, maxUploads)
	if err != nil {
		return Config{}, err
	}
	minFreeMB, err := parseNumber("MIN_FREE_DISK_MB", defaultMinFreeMB, 0, maxUploadMaxMB)
	if err != nil {
		return Config{}, err
	}
	libraryGB, err := parseNumber("LIBRARY_MAX_GB", 0, 0, maxLibraryGB)
	if err != nil {
		return Config{}, err
	}
	scanInterval, err := parseScanInterval(os.Getenv("SCAN_INTERVAL"))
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
		TrustedProxies:      trusted,
		Port:                os.Getenv("PORT"),
		DBDriver:            os.Getenv("DB_DRIVER"),
		DBPort:              os.Getenv("DB_PORT"),
		DBHost:              os.Getenv("DB_HOST"),
		DBName:              os.Getenv("DB_NAME"),
		DBUser:              os.Getenv("DB_USER"),
		DBPassword:          os.Getenv("DB_PASSWORD"),
		CORSOrigins:         splitList(os.Getenv("CORS_ORIGINS")),
		SetupToken:          setupToken,
		DataDir:             cmp.Or(os.Getenv("DATA_DIR"), defaultDataDir),
		UploadMaxMB:         uploadMaxMB,
		UploadMaxConcurrent: int(uploads),
		MinFreeDiskMB:       minFreeMB,
		LibraryMaxGB:        libraryGB,
		LibraryPaths:        splitList(os.Getenv("LIBRARY_PATHS")),
		ScanInterval:        scanInterval,
	}, nil
}

// parseNumber reads the environment variable key, a number from lo to hi. If it is not
// set, it returns fallback.
func parseNumber(key string, fallback, lo, hi int64) (int64, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("config: %s is %q, want a number from %d to %d", key, v, lo, hi)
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
