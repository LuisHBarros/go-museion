package library

import (
	"errors"
	"time"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/slug"
)

// Author is a person who wrote books in the library. Nationality is a two-letter
// country code such as "BR"; NewAuthor leaves it empty.
type Author struct {
	ID          int64
	Name        string
	Slug        string
	Image       string
	Nationality string // BR, PT, RU, DE
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ErrEmptyNameOnAuthor is returned by NewAuthor when the name is empty.
var ErrEmptyNameOnAuthor = errors.New("author: name is required")

// NewAuthor returns an author with both timestamps set to now in UTC. The words of
// the slug are sorted, so names that differ only in word order share a slug. It
// returns ErrEmptyNameOnAuthor for an empty name; the name is not trimmed.
func NewAuthor(name, image string) (*Author, error) {
	if name == "" {
		return nil, ErrEmptyNameOnAuthor
	}

	now := db.Now()
	return &Author{
		Name:      name,
		Slug:      slug.ToSlug(name, true),
		Image:     image,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}
