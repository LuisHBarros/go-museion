# Ingest module: implementation plan

Plan for `internal/modules/ingest` in **go-museion**, written to be handed to Claude Code.
It follows the repository as of commit `85607ff` (library CRUD merged) and the project design doc.

> **Before running Claude Code:** the repo has a `.noai` file. If Claude Code (or your own
> tooling) respects it, remove it or scope it before asking Claude Code to write code.

---

## 1. Goal

Ingest has one job: **turn a file into a book.** It receives a file (upload or scan), checks it,
reads its metadata, stores the bytes, and asks `library` to create the catalog rows.
It never serves files and never lists books; that is `library`'s job.

## 2. Hard constraints

- **Lightweight first.** Pure Go only, `CGO_ENABLED=0`. No external binaries (no Poppler,
  no ImageMagick, no `os/exec`). The Docker image stays `distroless/static`.
- **Low memory.** Stream files; never read a whole upload into memory. Hash while copying.
- **Respect module boundaries.** `scripts/check-modules.sh` fails if one module imports another
  module outside its `api` package. Ingest may import `internal/modules/library/api`, never
  `internal/modules/library` itself.
- **Every new direct dependency must be added to `depguard` in `.golangci.yml`.**
- Follow existing conventions: `New*` constructors, `db.Querier`, `db.WithTransaction`,
  `db.Translate`, `db.Dialect.Rebind`, SQL migrations in `migrations/<dialect>/`, `gofumpt`,
  `gocognit <= 15`, table-driven tests on SQLite in `t.TempDir()`.

## 3. Map

```mermaid
flowchart TD
    subgraph HTTP
        H[ingest handler<br/>POST /library/books/upload<br/>Sudo only]
    end
    subgraph Background
        S[scanner<br/>LIBRARY_PATHS, SCAN_INTERVAL]
        CQ[cover queue<br/>1-2 workers]
    end
    subgraph ingest
        P[pipeline.Ingest]
        D[detect<br/>magic bytes]
        FN[filename fallback]
        M[metadata parsers<br/>epub / cbz / cbr / pdf]
        C[covers<br/>resize to 300 and 600 px JPEG]
    end
    subgraph platform
        ST[storage.Storage<br/>local disk now, S3 later]
        DB[(db)]
    end
    subgraph library
        LA[library/api.Catalog]
        LS[library service<br/>owns the transaction]
    end

    H -->|multipart stream| P
    S -->|each new file| P
    P --> D
    P --> M
    M --> FN
    P -->|1. sha256 lookup| LA
    P -->|2. Put books/ab/cd/sha.ext| ST
    P -->|3. ImportBook| LA
    LA --> LS --> DB
    P -->|4. enqueue| CQ
    CQ --> C
    C -->|covers/uid/300.jpg, 600.jpg| ST
    C -->|SetCover| LA
```

## 4. Package layout

```
internal/platform/storage/
  storage.go          Storage interface, ObjectInfo, ErrNotFound
  local.go            Local backend rooted at DATA_DIR
  local_test.go

internal/modules/library/api/
  api.go              Catalog interface + BookDraft (the only thing ingest sees)

internal/modules/library/
  import.go           Service methods that implement api.Catalog
  import_test.go

internal/modules/ingest/
  service.go          Service, NewService, Ingest (the pipeline)
  upload.go           handler: multipart streaming, limits, deadlines
  scanner.go          walks LIBRARY_PATHS, skips known hashes
  detect.go           format from magic bytes
  filename.go         "Series Name v03 (2021).cbz" -> title, series, index, year
  covers.go           CoverQueue, resize, JPEG encode
  errors.go           ErrDuplicate, ErrUnsupportedFormat, ErrTooLarge
  metadata/
    metadata.go       Metadata struct + Parser interface
    epub.go
    comicinfo.go      shared by CBZ and CBR
    cbz.go
    cbr.go
    pdf.go
    testdata/         one tiny sample per format (made by the tests or committed, < 50 KB each)
  *_test.go
```

## 5. Contracts

### 5.1 Storage (`internal/platform/storage`)

```go
type Storage interface {
    Put(ctx context.Context, key string, r io.Reader, size int64) error
    Open(ctx context.Context, key string) (io.ReadSeekCloser, ObjectInfo, error)
    Delete(ctx context.Context, key string) error
    Exists(ctx context.Context, key string) (bool, error)
}
```

- Keys are content-addressed: `books/<sha[0:2]>/<sha[2:4]>/<sha256>.<ext>`, covers at
  `covers/<book uid>/<size>.jpg`.
- `Local.Put` writes to a temp file in the same directory, `fsync`s, then `os.Rename`s, so a
  crash never leaves a half-written book. Reject keys containing `..` or starting with `/`.
- `Open` returns `io.ReadSeekCloser` so HTTP range requests work later.

### 5.2 Library API (`internal/modules/library/api`)

```go
type BookDraft struct {
    Title, ISBN, Description, Language string
    Format       string   // epub | pdf | cbz | cbr
    StorageKey   string
    SHA256       string
    SizeBytes    int64
    OriginalName string
    Authors      []string // names, main author first
    Publisher    string   // "" = none
    Series       string   // "" = none
    SeriesIndex  float64
    PublishedAt  *time.Time
    GenreIDs     []int64  // from the upload form only
}

type Catalog interface {
    BookIDBySHA256(ctx context.Context, sum string) (id int64, found bool, err error)
    // ImportBook finds or creates authors, publisher and series by slug and
    // creates the book with its links, all in one transaction.
    ImportBook(ctx context.Context, d BookDraft) (bookID int64, err error)
    SetCover(ctx context.Context, bookID int64, coverKey string) error
}
```

The library `Service` implements it; `main.go` passes the service to `ingest.NewService` as an
`api.Catalog`. Find-or-create matches on `slug.ToSlug(name, true)` (the sorted-word key for names),
so "Tolkien, J.R.R." and "J.R.R. Tolkien" become one author. Unknown `GenreIDs` must fail
with a clear input error (foreign key violation via `db.IsForeignKeyViolation`).

### 5.3 Metadata (`ingest/metadata`)

```go
type Metadata struct {
    Title, Description, Language, ISBN string
    Authors       []string
    Publisher     string
    Series        string
    SeriesIndex   float64
    PublishedAt   *time.Time
    Cover         []byte // raw image bytes, nil if none found
}

type Parser interface {
    Parse(ctx context.Context, r io.ReaderAt, size int64) (*Metadata, error)
}
```

| Format | Source | Cover |
| --- | --- | --- |
| EPUB | `META-INF/container.xml` -> OPF (`archive/zip` + `encoding/xml`): dc:title, dc:creator (+ role), dc:publisher, dc:language, dc:date, dc:description, dc:identifier (ISBN), `calibre:series` / `calibre:series_index` and EPUB3 `belongs-to-collection` | manifest item with `properties="cover-image"`, else `<meta name="cover">`, else first image |
| CBZ | `ComicInfo.xml` in the zip: Series, Number, Title, Writer, Penciller, Publisher, Year/Month/Day, Summary, LanguageISO | first image by natural sort (`2.jpg` before `10.jpg`) |
| CBR | same as CBZ, read with `github.com/nwaples/rardecode/v2` | same as CBZ |
| PDF | Info dict and XMP via `github.com/pdfcpu/pdfcpu` | largest embedded image on page 1 if it covers most of the page; otherwise none (the web reader renders it later with pdf.js) |
| any | `filename.go` fills whatever the parser left empty | placeholder |

Parsers must be defensive: cap XML size (1 MB), cap entries read from archives, never trust
paths inside archives, and return partial metadata instead of failing when optional fields break.

## 6. The pipeline (`Service.Ingest`)

```go
func (s *Service) Ingest(ctx context.Context, src Source, genreIDs []int64) (bookID int64, err error)
// Source = name + io.Reader (+ optional known size)
```

1. Stream `src` to a temp file under `DATA_DIR/tmp`, computing SHA-256 with `io.MultiWriter`,
   stopping at `UPLOAD_MAX_MB` (`ErrTooLarge`). Always remove the temp file on return.
2. `detect` the format from the first 512 bytes. Unknown -> `ErrUnsupportedFormat`.
3. `catalog.BookIDBySHA256`. Found -> `ErrDuplicate{BookID}`.
4. Parse metadata with the format's parser; fill gaps from the file name; trim and cap lengths
   to what `library` validation accepts.
5. `storage.Put` the file under its content key. (Store first: a stored file with no book row is
   harmless and is overwritten by a retry; a book row with no file is not.)
6. `catalog.ImportBook`. On error, `storage.Delete` the key unless another book already uses it.
7. If metadata had cover bytes, enqueue `(bookID, coverBytes)` on the cover queue. Return.

Keep each step a small function so `gocognit` stays under 15.

## 7. Covers (`covers.go`)

- A `CoverQueue` with a buffered channel and 1 worker by default (2 max), started from `main`
  with the server context, like `RunSessionCleanup`.
- Decode with `image.Decode` (register `image/jpeg`, `image/png`, `golang.org/x/image/webp`),
  reject images over 40 megapixels before decoding (`image.DecodeConfig`).
- Resize to 300 px and 600 px wide with `golang.org/x/image/draw.CatmullRom`, encode JPEG q=80,
  `storage.Put`, then `catalog.SetCover`.
- Queue full -> drop and log; a later scan or "regenerate covers" admin action can redo it.

## 8. HTTP upload (`upload.go`)

- Route: `POST /library/books/upload`, wrapped with the existing `requireSudo` guard.
- Read with `r.MultipartReader()` (streaming), not `ParseMultipartForm`.
  Parts: one or more `file` parts and `genre_ids` (comma-separated).
- **The server has `ReadTimeout` and `WriteTimeout` of 10 s.** Large uploads will be cut off.
  In this handler, extend them with `http.NewResponseController(w).SetReadDeadline(...)` and
  `SetWriteDeadline(...)` (for example 10 minutes), and wrap the body in
  `http.MaxBytesReader(w, r.Body, maxTotal)`.
- Response: `201` with `{"results":[{"name":"x.epub","book_id":12},{"name":"y.cbz","error":"duplicate","book_id":7}]}`
  so a batch reports each file. Map errors: duplicate -> `"duplicate"` with the existing id,
  too large -> `413` for single-file uploads, unsupported -> `415`.

## 9. Scanner (`scanner.go`)

- Config `LIBRARY_PATHS` (comma-separated, read-only folders) and `SCAN_INTERVAL` (`0` = off,
  e.g. `6h`). Also exposed as `POST /library/scan` (Sudo) returning counts.
- `filepath.WalkDir`, skip hidden files and unknown extensions, open each file and call
  `Ingest` with no genres. Duplicates are counted as `skipped`, not errors.
- Never moves, renames or deletes files in `LIBRARY_PATHS`.
- One scan at a time (`sync.Mutex` TryLock); respects context cancellation.

## 10. Schema changes

New migration `0003_ingest` for **each** of `migrations/sqlite`, `postgres`, `mysql` (up and down):

- `books.sha256` text, unique (`books_sha256_key`)
- `books.size_bytes` integer not null default 0
- `books.original_name` text not null default ''
- `books.cover_key` text not null default ''

Update `booksTable` in `library/table.go` and the `Book` struct accordingly.

## 11. Config

Add to `config.Config` and `.env.example`:

| Variable | Default | Meaning |
| --- | --- | --- |
| `DATA_DIR` | `./data` | Local storage root and temp files |
| `UPLOAD_MAX_MB` | `1024` | Per-file cap |
| `LIBRARY_PATHS` | empty | Folders to scan, comma-separated |
| `SCAN_INTERVAL` | `0` | Go duration; `0` disables scheduled scans |

## 12. New dependencies (add to depguard)

- `github.com/nwaples/rardecode/v2` (CBR)
- `github.com/pdfcpu/pdfcpu` (PDF metadata and page-1 image)
- `golang.org/x/image` (WebP decode, resize)

Nothing else. No imaging libraries beyond `x/image`, no S3 client yet.

## 13. Build order (one PR each)

1. **Storage**: interface + local backend + tests (atomic write, key validation).
2. **Metadata parsers**: `detect`, `filename`, EPUB, CBZ/ComicInfo, CBR, PDF, each with
   table-driven tests and tiny fixtures generated in the test where possible.
3. **Library API**: migration `0003_ingest` (3 dialects), `library/api`, `ImportBook`,
   `BookIDBySHA256`, `SetCover`, tests for find-or-create and the single transaction.
4. **Pipeline + upload handler**: `Service.Ingest`, multipart handler, deadlines, wiring in `main.go`.
5. **Covers**: queue, resize, `SetCover`, wiring with graceful shutdown.
6. **Scanner**: config, scheduled and manual scans.

## 14. Definition of done

- `make lint` (gofmt, vet, module boundaries, govulncheck, golangci-lint) and `make test` pass.
- Uploading one EPUB, PDF, CBZ and CBR creates four books with authors, publisher and series
  found or created, genres attached, files in `DATA_DIR/books/...`, and covers where the file has one.
- Uploading the same file twice returns `duplicate` with the first book's id and stores nothing new.
- A 500 MB upload succeeds without the server's RSS growing by more than ~20 MB.
- A scan of a folder twice ingests each file once.
- No `os/exec`, no cgo, image still `distroless/static`.

## 15. Out of scope here

S3/RustFS backend, PublishWriting (Markdown writings), client-side PDF cover rendering, OPDS.
