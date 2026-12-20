// Package config reads the server's settings from environment variables and an
// optional .env file, or .env.example when there is no .env.
package config

import (
	"errors"
	"log"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Config holds the settings as they were read: nothing is validated and no
// defaults are applied, so an unset variable is an empty field. Port is the HTTP
// port. The DB fields are described in db.Options; for SQLite, DBName is the file
// path and the host, port, user and password are not used.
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
	CORSOrigins []string
}

// Load reads the settings from PORT, the DB_ variables and CORS_ORIGINS, after
// loading .env from the working directory, or .env.example if there is no .env.
// Variables already set in the environment win over the file. Having neither file
// is fine; an unreadable or malformed one is an error.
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

	return Config{
		Port:        os.Getenv("PORT"),
		DBDriver:    os.Getenv("DB_DRIVER"),
		DBPort:      os.Getenv("DB_PORT"),
		DBHost:      os.Getenv("DB_HOST"),
		DBName:      os.Getenv("DB_NAME"),
		DBUser:      os.Getenv("DB_USER"),
		DBPassword:  os.Getenv("DB_PASSWORD"),
		CORSOrigins: splitList(os.Getenv("CORS_ORIGINS")),
	}, nil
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
