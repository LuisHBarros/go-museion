package library

import (
	"errors"
	"time"

	"go-museion/internal/platform/slug"
)

type Author struct {
	ID          int64
	Name        string
	Slug        string
	Image       string
	Nationality string // BR, PT, RU, DE
	CreatedAt   time.Time
	UpdateAt    time.Time
}

var ErrEmptyNameOnAuthor = errors.New("author: name is required")

func NewAuthor(name string, image string) (*Author, error) {
	if name == "" {
		return nil, ErrEmptyNameOnAuthor
	}

	now := time.Now().UTC()
	return &Author{
		Name:      name,
		Slug:      slug.ToSlug(name, true),
		Image:     image,
		CreatedAt: now,
		UpdateAt:  now,
	}, nil
}
