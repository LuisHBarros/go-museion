package library

import (
	"errors"
	"time"

	"go-museion/internal/platform/slug"
)

// Genre is a category of books. Description is optional.
type Genre struct {
	ID          int64
	Name        string
	Description string
	Slug        string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ErrEmptyGenreName is returned by NewGenre when the name is empty.
var ErrEmptyGenreName = errors.New("genre: name is required")

// NewGenre returns a genre with both timestamps set to now in UTC. The words of
// the slug are sorted, so names that differ only in word order share a slug. It
// returns ErrEmptyGenreName for an empty name; the name is not trimmed.
func NewGenre(name string, description string) (*Genre, error) {
	if name == "" {
		return nil, ErrEmptyGenreName
	}
	now := time.Now().UTC()
	return &Genre{
		Name:        name,
		Description: description,
		Slug:        slug.ToSlug(name, true),
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil
}
