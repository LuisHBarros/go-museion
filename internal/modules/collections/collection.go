// Package collections lets users keep personal, ordered lists of books, and mark books
// as favorites. Only their owner can see or change them.
package collections

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go-museion/internal/platform/db"
)

// Limits. The lengths are in characters; the VARCHAR columns of the MySQL schema
// use the same numbers.
const (
	maxNameLength        = 100
	maxDescriptionLength = 1000
	maxCollections       = 500    // per user
	maxBooks             = 10_000 // per collection, and so per reorder
)

// Collection is a list of books of one user. BookCount is only set on collections
// read from the database.
type Collection struct {
	ID          int64
	UserID      int64
	Name        string
	Description string
	BookCount   int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// NewCollection returns a validated collection with its name and description
// trimmed and both timestamps set to now in UTC. It does not store it. Invalid
// input gives an *InputError.
func NewCollection(userID int64, name, description string) (*Collection, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, &InputError{Field: "name", Reason: "is required"}
	}
	if err := checkText("name", name, maxNameLength); err != nil {
		return nil, err
	}
	description = strings.TrimSpace(description)
	if err := checkText("description", description, maxDescriptionLength); err != nil {
		return nil, err
	}
	now := db.Now()
	return &Collection{UserID: userID, Name: name, Description: description, CreatedAt: now, UpdatedAt: now}, nil
}

// nameKey is what makes a name unique for its user.
func nameKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

func checkText(field, s string, maxLength int) error {
	if utf8.RuneCountInString(s) > maxLength {
		return &InputError{Field: field, Reason: fmt.Sprintf("is too long (maximum %d characters)", maxLength)}
	}
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) { // Postgres cannot store them
		return &InputError{Field: field, Reason: "has an invalid character"}
	}
	return nil
}
