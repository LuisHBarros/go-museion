package library

import (
	"errors"
	"go-museion/internal/slug"
	"time"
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

var ErrEmptyName = errors.New("book: name is required")

func NewAuthor(name string, image string) (*Author, error) {
	if name == "" {
		return nil, ErrEmptyName
	}

	now := time.Now().UTC()
	return &Author{
		Name:      name,
		Slug:      slug.ToSlug(name),
		Image:     image,
		CreatedAt: now,
		UpdateAt:  now,
	}, nil
}
