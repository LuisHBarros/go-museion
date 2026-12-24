package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"testing"

	authapi "go-museion/internal/modules/auth/api"
	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/db"
)

// countingQuerier counts the queries that go through it.
type countingQuerier struct {
	db.Querier
	n int
}

func (c *countingQuerier) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	c.n++
	return c.Querier.QueryContext(ctx, q, args...)
}

func (c *countingQuerier) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	c.n++
	return c.Querier.QueryRowContext(ctx, q, args...)
}

func TestSummaries(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, "POST", "authors", `{"name":"Terry Pratchett"}`, 201, nil)
	a.do(t, "POST", "authors", `{"name":"Neil Gaiman"}`, 201, nil)
	a.do(t, "POST", "books", `{"title":"Good Omens","format":"epub","storage_key":"a","author_ids":[2,1]}`, 201, nil)
	a.do(t, "POST", "books", `{"title":"Mort","format":"pdf","storage_key":"b","author_ids":[1]}`, 201, nil)
	a.do(t, "POST", "books", `{"title":"Beowulf","format":"cbz","storage_key":"c"}`, 201, nil)
	if err := a.svc.SetCover(t.Context(), 2, a.uid(t, 2), "covers/2/600.jpg", api.BackendLocal); err != nil {
		t.Fatal(err)
	}
	uid := a.uid(t, 2)
	omens := api.BookSummary{ID: 1, Title: "Good Omens", Slug: "good-omens", Format: "epub", Authors: []string{"Neil Gaiman", "Terry Pratchett"}}
	mort := api.BookSummary{ID: 2, Title: "Mort", Slug: "mort", Format: "pdf", CoverURL: "/2/" + uid + "/cover", Authors: []string{"Terry Pratchett"}}
	beowulf := api.BookSummary{ID: 3, Title: "Beowulf", Slug: "beowulf", Format: "cbz", Authors: []string{}}

	ctx := authapi.WithReaderSigner(t.Context(), func(id int64, bookUID, kind string) string {
		return fmt.Sprintf("/%d/%s/%s", id, bookUID, kind)
	})
	tests := []struct {
		name    string
		ids     []int64
		want    []api.BookSummary
		queries int
	}{
		{"none", nil, nil, 0},
		{"keeps the order", []int64{3, 1, 2}, []api.BookSummary{beowulf, omens, mort}, 2},
		{"skips unknown ids", []int64{99, 2}, []api.BookSummary{mort}, 2},
		{"only unknown ids", []int64{99}, []api.BookSummary{}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := &countingQuerier{Querier: a.conn}
			got, err := summaries(ctx, conn, db.SQLite, tt.ids)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
			if conn.n != tt.queries {
				t.Errorf("%d queries, want %d", conn.n, tt.queries)
			}
		})
	}

	if got, err := a.svc.Summaries(t.Context(), []int64{2}); err != nil || len(got) != 1 || got[0].CoverURL != "" {
		t.Errorf("without a signer: %+v, %v; want no link", got, err)
	}
	if _, err := a.svc.Summaries(t.Context(), make([]int64, api.MaxSummaries+1)); err == nil {
		t.Error("too many ids were accepted")
	}
}

func TestBookFormat(t *testing.T) {
	a := newTestAPI(t)
	a.do(t, "POST", "books", `{"title":"Mort","format":"pdf","storage_key":"b"}`, 201, nil)
	if got, uid, err := a.svc.BookFormat(t.Context(), 1); got != "pdf" || uid != a.uid(t, 1) || err != nil {
		t.Errorf("BookFormat = %q, %q, %v; want pdf and the uid of the book", got, uid, err)
	}
	if _, _, err := a.svc.BookFormat(t.Context(), 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown book: %v, want ErrNotFound", err)
	}
}
