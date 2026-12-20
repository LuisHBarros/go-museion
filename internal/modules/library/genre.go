package library

import (
	"errors"
	"time"

	"go-museion/internal/platform/slug"
)

type Genre struct {
	ID          int64
	Name        string
	Description string
	Slug        string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

var ErrEmptyGenreName = errors.New("genre: name is required")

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
