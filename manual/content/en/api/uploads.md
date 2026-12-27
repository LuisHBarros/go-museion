# Add books

Send one file or many, read what happened to each, and know when to try again. Only the owner of the server may do this.

## One file

```sh Upload one file
curl localhost:8000/library/books/upload \
  -H "Authorization: Bearer $TOKEN" \
  -F file=@pride-and-prejudice.epub
```

```json 201 Created
{
  "results": [
    {"name": "pride-and-prejudice.epub", "book_id": 1}
  ]
}
```

The book exists now. Its cover follows a moment later. EPUB, PDF, CBZ and CBR are accepted.

## Several files

Repeat `file`. To give them all some genres, put `genre_ids=1,2` **before** the first file.

```sh Upload four files
curl localhost:8000/library/books/upload \
  -H "Authorization: Bearer $TOKEN" \
  -F file=@moby-dick.epub \
  -F file=@alice.epub \
  -F file=@pride-and-prejudice.epub \
  -F file=@notes.txt
```

```json 201 Created
{
  "results": [
    {"name": "moby-dick.epub", "book_id": 2},
    {"name": "alice.epub", "book_id": 3},
    {"name": "pride-and-prejudice.epub", "book_id": 1, "error": "duplicate"},
    {"name": "notes.txt", "error": "unsupported format"}
  ]
}
```

`201` does not mean that every file went in. Read each result. A `duplicate` is a file the library already has, and `book_id` says which book.

## When one file fails

With a single file, its failure is also the status of the request.

```sh Upload a text file
curl localhost:8000/library/books/upload \
  -H "Authorization: Bearer $TOKEN" \
  -F file=@notes.txt
```

```json 415 Unsupported Media Type
{
  "error": "unsupported format",
  "results": [
    {"name": "notes.txt", "error": "unsupported format"}
  ]
}
```

| Status | Meaning | Do |
|---|---|---|
| `413` | the file or the whole upload is too large | send less at once |
| `503` | too many uploads are running | wait `Retry-After` seconds |
| `507` | the disk or the library is full | stop, and tell the owner |

A single duplicate is `201`: the book is there. One upload can hold about ten files of the largest size allowed.

## Upload from Go

This streams each file, one request per file, and waits when the server is busy.

```go upload.go
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const server = "http://localhost:8000"

// An upload takes as long as the file is big.
var client = &http.Client{Timeout: 10 * time.Minute}

var errBusy = errors.New("server is busy")

type result struct {
	Name   string `json:"name"`
	BookID int64  `json:"book_id"`
	Error  string `json:"error"`
}

// upload sends one file. It streams it, so a large book
// is never held in memory.
func upload(token, path string) (res result, wait time.Duration, err error) {
	file, err := os.Open(path)
	if err != nil {
		return res, 0, err
	}
	defer file.Close()

	body, pipe := io.Pipe()
	form := multipart.NewWriter(pipe)
	req, err := http.NewRequest(http.MethodPost,
		server+"/library/books/upload", body)
	if err != nil {
		return res, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", form.FormDataContentType())
	// Ask first, so a busy server answers before the file is sent.
	req.Header.Set("Expect", "100-continue")

	go func() {
		part, err := form.CreateFormFile("file", filepath.Base(path))
		if err == nil {
			_, err = io.Copy(part, file)
		}
		if err == nil {
			err = form.Close()
		}
		_ = pipe.CloseWithError(err)
	}()

	reply, err := client.Do(req)
	if err != nil {
		return res, 0, err
	}
	defer reply.Body.Close()

	if reply.StatusCode == http.StatusServiceUnavailable {
		seconds, err := strconv.Atoi(reply.Header.Get("Retry-After"))
		if err != nil {
			seconds = 30
		}
		return res, time.Duration(seconds) * time.Second, errBusy
	}
	var answer struct {
		Error   string   `json:"error"`
		Results []result `json:"results"`
	}
	if err := json.NewDecoder(reply.Body).Decode(&answer); err != nil {
		return res, 0, fmt.Errorf("%s: %w", reply.Status, err)
	}
	if len(answer.Results) == 0 {
		return res, 0, fmt.Errorf("%s: %s", reply.Status, answer.Error)
	}
	return answer.Results[0], 0, nil
}

func main() {
	token := os.Getenv("TOKEN")
	for _, path := range os.Args[1:] {
		res, wait, err := upload(token, path)
		for try := 1; errors.Is(err, errBusy) && try < 5; try++ {
			time.Sleep(wait)
			res, wait, err = upload(token, path)
		}
		switch {
		case err != nil:
			log.Fatalf("%s: %v", path, err)
		case res.Error == "":
			fmt.Printf("%s: added as book %d\n", res.Name, res.BookID)
		default:
			fmt.Printf("%s: %s\n", res.Name, res.Error)
		}
	}
}
```

```sh
TOKEN=$TOKEN go run upload.go emma.epub notes.txt
```

```text
emma.epub: added as book 6
notes.txt: unsupported format
```

`Expect: 100-continue` matters. Without it, a busy server answers while you are still sending, and you may see a broken connection instead of the `503`.

## Scan the server's folders

If the owner set [`LIBRARY_PATHS`](../../../../docs/reference/configuration.md), you can ask for a scan of them.

```sh Scan now
curl -X POST localhost:8000/library/scan \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{"added": 2, "skipped": 0, "failed": 1}
```

The answer comes when the scan is done, which can take very long the first time, so give your request no short timeout. If you hang up, the scan stops. `409` means one is already running.

The rules of scans are in [ingest](../../../../docs/reference/ingest.md#folder-scans).
