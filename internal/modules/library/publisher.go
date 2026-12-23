package library

import (
	"errors"
	"time"

	"go-museion/internal/platform/db"
	"go-museion/internal/platform/slug"
)

// Publisher is a company that publishes books. Logo is optional.
type Publisher struct {
	ID        int64
	Name      string
	Slug      string
	Logo      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ErrEmptyPublisherName is returned by NewPublisher when the name is empty.
var ErrEmptyPublisherName = errors.New("publisher: name is required")

// NewPublisher returns a publisher with both timestamps set to now in UTC. It
// returns ErrEmptyPublisherName for an empty name; the name is not trimmed.
func NewPublisher(name, logo string) (*Publisher, error) {
	if name == "" {
		return nil, ErrEmptyPublisherName
	}
	now := db.Now()

	return &Publisher{
		Name:      name,
		Slug:      slug.ToSlug(name, false),
		Logo:      logo,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}
