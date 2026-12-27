# Find and open books

List the books, narrow the list, page through it, and fetch a cover, a file or one page of a comic.

You need a token in `$TOKEN`, as in [your first request](index.md).

## Search

```sh Books by or about Austen
curl -G localhost:8000/library/books \
  -d q=austen \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "items": [
    {
      "id": 1,
      "title": "Pride and Prejudice",
      "authors": ["Jane Austen"],
      "format": "epub",
      "file_url": "/library/books/1/file?uid=1\u0026exp=1798387200\u0026sig=QTpB...",
      "cover_url": "/library/books/1/cover?uid=1\u0026exp=1798387200\u0026sig=JTm_...",
      ...
    }
  ],
  "total": 1
}
```

`q` takes 2 to 100 characters. Every word must match the title, an author, the series or the publisher. Case and accents do not count.

## Filter and sort

- `format=epub`, `pdf`, `cbz` or `cbr`. Repeat it to allow several.
- `author_id`, `series_id`, `publisher_id`, `genre_id`, one id each.
- `sort=title` (the default), `newest`, or `series`, which needs a `series_id`.

Filters add up with `q` and with each other.

```sh A sort that needs more
curl -G localhost:8000/library/books \
  -d sort=series \
  -H "Authorization: Bearer $TOKEN"
```

```json 400 Bad Request
{
  "error": "sort series requires series_id"
}
```

## Page through

`limit` goes from 1 to 200, 50 by default, and `offset` skips. `total` counts every match, so you know when to stop. This program prints the whole library:

```go list.go
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

const server = "http://localhost:8000"

var client = &http.Client{Timeout: 15 * time.Second}

type book struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Format string `json:"format"`
}

type page struct {
	Items []book `json:"items"`
	Total int    `json:"total"`
}

func get(token string, query url.Values) (p page, err error) {
	req, err := http.NewRequest(http.MethodGet,
		server+"/library/books?"+query.Encode(), nil)
	if err != nil {
		return p, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return p, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return p, fmt.Errorf("list books: %s", res.Status)
	}
	return p, json.NewDecoder(res.Body).Decode(&p)
}

func main() {
	const limit = 200
	for offset := 0; ; offset += limit {
		p, err := get(os.Getenv("TOKEN"), url.Values{
			"limit":  {strconv.Itoa(limit)},
			"offset": {strconv.Itoa(offset)},
		})
		if err != nil {
			log.Fatal(err)
		}
		for _, b := range p.Items {
			fmt.Printf("%d\t%s\t%s\n", b.ID, b.Format, b.Title)
		}
		if offset+len(p.Items) >= p.Total || len(p.Items) == 0 {
			return
		}
	}
}
```

```sh
TOKEN=$TOKEN go run list.go
```

```text
3	epub	Alice's Adventures in Wonderland
6	epub	Emma
4	pdf	Flatland
5	cbz	Little Nemo v01
2	epub	Moby-Dick
1	epub	Pride and Prejudice
```

## Covers and files

`GET /library/books/{id}` returns one book, with the same fields as in the list. Its `file_url` and `cover_url` are [signed links](../../../../docs/reference/auth.md#signed-links). They are relative, so put the server's address in front. In JSON, `\u0026` is an `&`, and your JSON parser turns it back.

A signed link needs no token, so it works as the source of an image. It lasts one to two hours. Fetch the book again for a new one.

```sh A cover, large
curl -o cover.jpg \
  "localhost:8000/library/books/1/cover?size=600" \
  -H "Authorization: Bearer $TOKEN"
```

`size` is 300 (the default) or 600. A book without a cover has no `cover_url` and answers `404`. A new book has none for a moment, while it is made.

The file route honours `Range`, so you can resume a download. Add `download=1` to get the original file name.

## Comic pages

A CBZ or CBR book also has a `pages_url`.

```sh List the pages
curl localhost:8000/library/books/5/pages \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "count": 3,
  "pages": [
    {"index": 0, "name": "001.png", "width": 0, "height": 0},
    ...
  ]
}
```

A width or height of 0 means unknown. Fetch a page at `/library/books/5/pages/0`, counting from zero. With the signed link, add `/0` before the `?`. Asking for the pages of an EPUB or a PDF answers `400`.

All the parameters are under [book search](../../../../docs/reference/routes.md#book-search) and [reader](../../../../docs/reference/routes.md#reader).
