// Package db opens the database and hides the differences between SQLite,
// Postgres and MySQL from the repositories.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite" // registers "sqlite"
)

// Options are the connection settings read from the environment.
type Options struct {
	Driver   string // sqlite | postgres (or postgresql) | mysql
	Host     string
	Port     string
	Name     string // database name; for SQLite, the file path
	User     string
	Password string
	// MultiStatements lets one Exec run several statements. Only the
	// migration command sets it; MySQL needs it explicitly, and leaving it
	// off for the server limits what a SQL injection could do.
	MultiStatements bool
}

// Open connects to the configured database, checks it answers, and returns
// the dialect the repositories need.
func Open(ctx context.Context, o Options) (*sql.DB, Dialect, error) {
	var (
		conn    *sql.DB
		dialect Dialect
		err     error
	)
	switch strings.ToLower(strings.TrimSpace(o.Driver)) {
	case "sqlite", "sqlite3":
		if o.Name == "" {
			return nil, "", fmt.Errorf("db: DB_NAME (the SQLite file path) is required")
		}
		// Foreign keys are off by default in SQLite; busy_timeout avoids
		// immediate "database is locked" errors under concurrent writes.
		dialect = SQLite
		conn, err = sql.Open("sqlite", "file:"+o.Name+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	case "postgres", "postgresql":
		dialect = Postgres
		conn, err = openPostgres(o)
	case "mysql":
		dialect = MySQL
		c := mysql.NewConfig()
		c.User = o.User
		c.Passwd = o.Password
		c.Net = "tcp"
		c.Addr = net.JoinHostPort(o.Host, o.Port)
		c.DBName = o.Name
		c.ParseTime = true // scan DATETIME into time.Time
		c.Loc = time.UTC
		c.MultiStatements = o.MultiStatements
		conn, err = sql.Open("mysql", c.FormatDSN())
	default:
		return nil, "", fmt.Errorf("db: unknown DB_DRIVER %q (want sqlite, postgres or mysql)", o.Driver)
	}

	if err != nil {
		return nil, "", fmt.Errorf("db: open %s: %w", dialect, err)
	}
	if dialect == SQLite {
		// One writer at a time; avoids SQLITE_BUSY between pooled connections.
		conn.SetMaxOpenConns(1)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := conn.PingContext(pingCtx); err != nil {
		_ = conn.Close()
		return nil, "", fmt.Errorf("db: ping %s: %w", dialect, err)
	}
	return conn, dialect, nil
}

// openPostgres reads times back in UTC, as the other drivers do. By default pgx gives
// them the time zone of the server process, which would then show in the API.
func openPostgres(o Options) (*sql.DB, error) {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(o.User, o.Password),
		Host:   net.JoinHostPort(o.Host, o.Port),
		Path:   "/" + o.Name,
	}
	c, err := pgx.ParseConfig(u.String())
	if err != nil {
		return nil, err
	}
	return stdlib.OpenDB(*c, stdlib.OptionAfterConnect(func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterType(&pgtype.Type{
			Name: "timestamptz", OID: pgtype.TimestamptzOID, Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
		})
		return nil
	})), nil
}
