package db

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenSQLite(t *testing.T) {
	conn, dialect, err := Open(t.Context(), Options{Driver: " SQLite3 ", Name: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if dialect != SQLite {
		t.Errorf("dialect = %q, want %q", dialect, SQLite)
	}
	var foreignKeys int
	if err := conn.QueryRowContext(t.Context(), `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil || foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, %v, want 1", foreignKeys, err)
	}
}

func TestOpenErrors(t *testing.T) {
	// A port that was just closed, so that nothing answers on it.
	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		opts Options
		want string
	}{
		{"unknown driver", Options{Driver: "oracle"}, `unknown DB_DRIVER "oracle"`},
		{"sqlite without a file", Options{Driver: "sqlite"}, "DB_NAME"},
		{"postgres down", Options{Driver: "postgres", Host: host, Port: port, Name: "db", User: "u", Password: "secret"}, "ping postgres"},
		{"mysql down", Options{Driver: "mysql", Host: host, Port: port, Name: "db", User: "u", Password: "secret"}, "ping mysql"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, _, err := Open(t.Context(), tt.opts)
			if err == nil {
				_ = conn.Close()
				t.Fatal("no error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to contain %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error = %v, it shows the password", err)
			}
		})
	}
}
