package config

import (
	"errors"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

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

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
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
