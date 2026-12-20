package library

import (
	"errors"
	"time"

	"go-museion/internal/platform/slug"
)

// Series is an ordered group of books. Each book holds its own position, in
// Book.SeriesIndex.
type Series struct {
	ID        int64
	Name      string
	Slug      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ErrEmptySeriesName is returned by NewSeries when the name is empty.
var ErrEmptySeriesName = errors.New("series: name is required")

// NewSeries returns a series with both timestamps set to now in UTC. The words of
// the slug are sorted, so names that differ only in word order share a slug. It
// returns ErrEmptySeriesName for an empty name; the name is not trimmed.
func NewSeries(name string) (*Series, error) {
	if name == "" {
		return nil, ErrEmptySeriesName
	}
	now := time.Now().UTC()
	return &Series{
		Name:      name,
		Slug:      slug.ToSlug(name, true),
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}
