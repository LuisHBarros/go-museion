package library

import (
	"errors"
	"go-museion/internal/platform/slug"
	"time"
)

type Series struct {
	ID        int64
	Name      string
	Slug      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

var (
	ErrEmptySeriesName = errors.New("series: name is required")
)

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
