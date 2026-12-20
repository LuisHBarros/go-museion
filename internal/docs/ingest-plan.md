# Ingest module: execution plan

How [ingest-module.md](ingest-module.md) is built. That document is the spec; this one has the order of
the work and the decisions the spec leaves open. Every step is test first: write the tests, see them
fail, then implement.

## Order

| Step | Work | Files |
| --- | --- | --- |
| 0 | Contracts and dependencies, so the next steps can run in parallel | `storage/storage.go`, `library/api/api.go`, `ingest/metadata/metadata.go`, `go.mod`, `.golangci.yml` |
| 1a | Local storage, format detection, file names, covers | `storage/local.go`, `ingest/{detect,filename,covers}.go` |
| 1b | EPUB, CBZ and CBR parsers | `ingest/metadata/{epub,comicinfo,cbz,cbr}.go` |
| 1c | PDF parser | `ingest/metadata/pdf.go` |
| 1d | Migration `0003_ingest` and the library API | `migrations/*/0003_ingest.*`, `library/import.go`, `library/table.go` |
| 1e | Config, pipeline, upload, scanner | `config.go`, `ingest/{errors,service,upload,scanner}.go` |
| 2 | Wiring, end-to-end tests, migrations on Postgres and MySQL, memory check | `main.go`, `Dockerfile` |
| 3 | Independent review, then lint and tests | |

## Decisions

- **`sha256` is nullable.** Books created through `POST /library/books` have no file hash, and several
  NULLs do not violate the unique index.
- **`PUT /library/books/{id}` keeps the ingest columns.** It replaces every column, so without special
  care an edit would erase `sha256`, `size_bytes`, `original_name` and `cover_key`.
- **Detection uses the magic bytes first and the extension second.** A plain ZIP is a CBZ only if it is
  named like a comic or EPUB, so a `.docx` is refused. A RAR named `.cbz` is a CBR, and the reverse.
- **One ingest at a time per hash.** Otherwise a failed import could delete the file a concurrent
  upload of the same book has just stored.
- **A file whose metadata cannot be read is still imported**, named after the file.
- **`genre_ids` must come before the files** in the form, because files are processed as they stream in.
- **The scanner hashes a file before ingesting it**, so known files are never copied again.
- **The cover queue waits for a free slot before it drops.** The scanner skips known hashes, so a
  dropped cover would not be redone by a later scan. On shutdown, scans stop at once and the queue
  is finished.
- **A cover is only saved if its book still exists**, checked by hash: SQLite gives the id of a deleted
  book to the next one.
- **Work per file is bounded**, since a few hundred bytes can ask for minutes of it: at most 50 authors,
  64 MB of decoded PDF streams, 30 s per PDF, 1 minute per CBR, covers up to 8000 px high.
- **Covers are never enlarged**, and `cover_key` holds the key of the 600 px file.
