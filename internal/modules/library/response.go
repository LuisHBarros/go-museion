package library

import (
	"context"
	"time"

	authapi "go-museion/internal/modules/auth/api"
)

type authorResponse struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Image       string    `json:"image"`
	Nationality string    `json:"nationality"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func toAuthorResponse(_ context.Context, a *Author) authorResponse { return authorResponse(*a) }

type genreResponse struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Slug        string    `json:"slug"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func toGenreResponse(_ context.Context, g *Genre) genreResponse { return genreResponse(*g) }

type publisherResponse struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	Logo      string    `json:"logo"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toPublisherResponse(_ context.Context, p *Publisher) publisherResponse {
	return publisherResponse(*p)
}

type seriesResponse struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toSeriesResponse(_ context.Context, s *Series) seriesResponse { return seriesResponse(*s) }

// bookResponse has null for a series, publisher or date the book does not have. It has no
// CoverURL until the cover is made, nor PagesURL if the book is not a comic.
type bookResponse struct {
	FileURL     string `json:"file_url,omitempty"`
	CoverURL    string `json:"cover_url,omitempty"`
	PagesURL    string `json:"pages_url,omitempty"`
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	SortTitle   string `json:"sort_title"`
	Slug        string `json:"slug"`
	ISBN        string `json:"isbn"`
	Description string `json:"description"`
	Language    string `json:"language"`
	Format      Format `json:"format"`
	StorageKey  string `json:"storage_key"`
	// StorageBackend is read-only: the backend that holds the file.
	StorageBackend string    `json:"storage_backend"`
	SeriesID       *int64    `json:"series_id"`
	SeriesIndex    float64   `json:"series_index"`
	PublisherID    *int64    `json:"publisher_id"`
	Authors        []string  `json:"authors,omitzero"`
	AuthorIDs      []int64   `json:"author_ids"`
	GenreIDs       []int64   `json:"genre_ids"`
	PublishedAt    *string   `json:"published_at"` // YYYY-MM-DD
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func toBookResponse(ctx context.Context, b *Book) bookResponse {
	var published *string
	if b.PublishedAt != nil {
		s := b.PublishedAt.Format(time.DateOnly)
		published = &s
	}
	var file, cover, pages string
	if sign := authapi.ReaderSigner(ctx); sign != nil {
		file = sign(b.ID, b.UID, "file")
		if b.CoverKey != "" {
			cover = sign(b.ID, b.UID, "cover")
		}
		if b.Format == FormatCBZ || b.Format == FormatCBR {
			pages = sign(b.ID, b.UID, "page")
		}
	}
	return bookResponse{
		FileURL: file, CoverURL: cover, PagesURL: pages,
		ID:             b.ID,
		Title:          b.Title,
		SortTitle:      b.SortTitle,
		Slug:           b.Slug,
		ISBN:           b.ISBN,
		Description:    b.Description,
		Language:       b.Language,
		Format:         b.Format,
		StorageKey:     b.StorageKey,
		StorageBackend: b.StorageBackend,
		SeriesID:       b.SeriesID,
		SeriesIndex:    b.SeriesIndex,
		PublisherID:    b.PublisherID,
		Authors:        b.Authors,
		AuthorIDs:      append([]int64{}, b.AuthorIDs...), // [] rather than null
		GenreIDs:       append([]int64{}, b.GenreIDs...),
		PublishedAt:    published,
		CreatedAt:      b.CreatedAt,
		UpdatedAt:      b.UpdatedAt,
	}
}
