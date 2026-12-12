package library

import (
	"errors"
	"time"
)

type Genre struct {
	ID          int64
	Name        string
	Description string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

var ErrEmptyGenreName = errors.New("genre: name is required")

func createGenre(name string, description string) (*Genre, error) {
	if name == "" {
		return nil, ErrEmptyGenreName
	}
	now := time.Now().UTC()
	return &Genre{
		Name:        name,
		Description: description,
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil

}
