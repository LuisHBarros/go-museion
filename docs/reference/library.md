# Library

This page covers the catalog and what each user keeps about it: collections, favorites, reading progress and bookmarks. It is for whoever uses the server or writes a client for it.

The routes are in [Routes](routes.md), and the exact fields in [`api/openapi.yaml`](../../api/openapi.yaml).

## Catalog

There is create, read, update and delete for five resources: **authors, genres, publishers, series and books**. Any user can read them. Only `sudo` can change them.

- Every resource gets a slug from its name or title. Two authors, genres, publishers or series can't have the same slug. Books can.
- The order of the words does not count for an author's slug.
- Books link to authors (ordered, main author first), genres, one publisher and one series (with a `series_index`).
- A `PUT` replaces the whole item: a field that is left out is cleared.
- Deleting an author, genre, publisher or series that a book still uses answers `409`.
- Deleting a book also deletes its file and covers, see [Deleting files](storage.md#deleting-files). It also removes it from collections and favorites, and deletes its reading progress and bookmarks.
- Formats: `epub`, `pdf`, `cbz`, `cbr`.

Most books come from [Ingest](ingest.md). A book can also be created with `POST`, as a manual entry:

- The `format` and `storage_key` of a book describe its stored file, so they are set once, when the book is created. A `PUT` can leave them out, send them empty (which counts as left out) or send back the same values. Anything else answers `400`.
- The `storage_key` is required. It is a relative path in its simplest form: `comics/one.cbz`, not `/comics//one.cbz`. It can't be under `books/` or `covers/`, where the server keeps its own files.
- `POST` does not upload a file. On local storage the key is a path inside `DATA_DIR`.

## Collections

A collection is a personal, ordered list of books. Only its owner can see or change it: for anyone else, `sudo` included, it answers `404`.

- Names are unique per user, ignoring case. A name has at most 100 characters and a description at most 1,000.
- A book added goes to the end. Adding it again changes nothing.
- A reorder must list exactly the books of the collection, each once.
- Deleting a book removes it from every collection. Deleting a user removes their collections.
- Limits: 500 collections per user and 10,000 books per collection. Over them, the answer is `422`.

**Favorites** are a flag of each user on a book, not a collection, so they cannot be renamed or deleted by mistake. They are private too. To show which books of a list are favorites, ask `/me/favorites/ids` about the ids of that list, at most 200 at a time.

## Reading progress

Where each user is in each book, for "Continue reading" and for marking books finished. Progress is private to its user, and goes away with the user or the book.

`locator` is the exact place, at most 1,024 characters. Its form depends on the format of the book:

| Format   | Locator                              | Example                        |
|----------|--------------------------------------|--------------------------------|
| epub     | `cfi:` and the EPUB CFI (not parsed) | `cfi:epubcfi(/6/14!/4/2/1:10)` |
| pdf      | `page:` and the page, from 1         | `page:42`                      |
| cbz, cbr | `page:` and the page, from 0         | `page:17`                      |

- `percent` goes from 0 to 1 and is required. From 0.99 the book is marked finished. A save with `"finished": true` marks it finished too.
- The last save wins, also between devices.
- Each user can save twice a second; more answers `429`. Clients should save at most every 5 seconds.

## Bookmarks

Places a user marked in a book. Each can have a note and a quote (the marked text), of up to 1,000 characters each. They are private and go away with the user or the book, like progress, and use the same `locator` and `percent`.

- `percent` gives their order.
- Several can be at the same place.
- The limit is 1,000 per user in one book. Over it, the answer is `422`.
- The note and the quote can be changed later, the place cannot.
