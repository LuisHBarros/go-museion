package library

import "time"

type Series struct {
	ID        int64
	Name      string
	SortName  string
	CreatedAt time.Time
	UpdatedAt time.Time
}
