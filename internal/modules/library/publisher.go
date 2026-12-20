package library

import (
	"errors"
	"time"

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

// NewPublisher returns a publisher with both timestamps set to now in UTC. The words of
// the slug are sorted, so names that differ only in word order share a slug. It
// returns ErrEmptyPublisherName for an empty name; the name is not trimmed.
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
