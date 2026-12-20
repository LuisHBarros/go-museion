package library

import (
	"errors"
	"time"

	"go-museion/internal/platform/slug"
)

type Publisher struct {
	ID        int64
	Name      string
	Slug      string
	Logo      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

var ErrEmptyPublisherName = errors.New("publisher: name is required")

func NewPublisher(name string, logo string) (*Publisher, error) {
	if name == "" {
		return nil, ErrEmptyPublisherName
	}
	now := time.Now().UTC()

	return &Publisher{
		Name:      name,
		Slug:      slug.ToSlug(name, true),
		Logo:      logo,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}
