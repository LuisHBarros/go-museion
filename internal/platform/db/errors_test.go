package db

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestConstraintViolations(t *testing.T) {
	conn := newTestDB(t)
	for _, q := range []string{
		`PRAGMA foreign_keys = 1`,
		`CREATE TABLE parents (id INTEGER PRIMARY KEY, name TEXT UNIQUE)`,
		`CREATE TABLE children (parent_id INTEGER REFERENCES parents(id))`,
		`INSERT INTO parents VALUES (1, 'a')`,
	} {
		if _, err := conn.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	sqliteError := func(q string) error {
		_, err := conn.ExecContext(t.Context(), q)
		if err == nil {
			t.Fatalf("%s: no error", q)
		}
		return err
	}

	tests := []struct {
		name               string
		err                error
		unique, foreignKey bool
	}{
		{"nil", nil, false, false},
		{"other", errors.New("other"), false, false},
		{"sqlite unique", sqliteError(`INSERT INTO parents VALUES (2, 'a')`), true, false},
		{"sqlite primary key", sqliteError(`INSERT INTO parents VALUES (1, 'b')`), true, false},
		{"sqlite foreign key", sqliteError(`INSERT INTO children VALUES (9)`), false, true},
		{"sqlite syntax", sqliteError(`INSERT`), false, false},
		{"postgres unique", &pgconn.PgError{Code: "23505"}, true, false},
		{"postgres foreign key", &pgconn.PgError{Code: "23503"}, false, true},
		{"mysql unique", &mysql.MySQLError{Number: 1062}, true, false},
		{"mysql parent has children", &mysql.MySQLError{Number: 1451}, false, true},
		{"mysql missing parent", &mysql.MySQLError{Number: 1452}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsUniqueViolation(tt.err); got != tt.unique {
				t.Errorf("IsUniqueViolation(%v) = %v, want %v", tt.err, got, tt.unique)
			}
			if got := IsForeignKeyViolation(tt.err); got != tt.foreignKey {
				t.Errorf("IsForeignKeyViolation(%v) = %v, want %v", tt.err, got, tt.foreignKey)
			}
		})
	}
}

func TestTranslate(t *testing.T) {
	if err := Translate(nil); err != nil {
		t.Errorf("Translate(nil) = %v", err)
	}
	if err := Translate(sql.ErrNoRows); !errors.Is(err, ErrNotFoundOnDB) {
		t.Errorf("Translate(sql.ErrNoRows) = %v, want ErrNotFoundOnDB", err)
	}
	duplicate := &pgconn.PgError{Code: "23505"}
	if err := Translate(duplicate); !errors.Is(err, ErrConflictOnDB) || !errors.Is(err, duplicate) {
		t.Errorf("Translate(duplicate) = %v, want ErrConflictOnDB with the cause", err)
	}
	other := errors.New("other")
	if err := Translate(other); !errors.Is(err, other) || errors.Is(err, ErrConflictOnDB) {
		t.Errorf("Translate(other) = %v, want it unchanged", err)
	}
}
