# Progress and bookmarks

Save where a reader is, so that another device can go on from there, and mark places to come back to. Each user sees only their own.

## Say where you are

A save has a `locator`, the exact place, and a `percent` from 0 to 1. The locator depends on the format:

| Format | Locator | Counts from |
|---|---|---|
| EPUB | `cfi:epubcfi(...)`, an EPUB CFI | |
| PDF | `page:42` | 1 |
| CBZ, CBR | `page:17` | 0 |

```sh Save progress in book 1
curl -i -X PUT localhost:8000/library/books/1/progress \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
       "percent": 0.42}'
```

```text 204 No Content
(no body)
```

Read it back:

```sh Where was I?
curl localhost:8000/library/books/1/progress \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "book_id": 1,
  "locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
  "percent": 0.42,
  "finished": false,
  "updated_at": "2026-12-27T14:16:08.810579Z"
}
```

`404` means there is none yet. Open the book at its start. `DELETE` on the same address marks it unread.

The server does not parse the CFI. Use one that your own EPUB renderer can open, and know that another client must open it too.

## Finished

From 0.99 the book counts as finished, because nobody turns the last pages of notes. You can also send `"finished": true`.

`percent` is required. Leaving it out is an error, not a jump to the start:

```json 400 Bad Request
{
  "error": "percent is required"
}
```

## How often to save

Save at most every 5 seconds, and once when the book is closed. The server takes two saves a second from each user. More answers `429`:

```text 429 Too Many Requests
Retry-After: 1

{"error":"too many saves, try again later"}
```

The last save wins, also between devices. There is no merging. So do not save a position before you have read the stored one, or a device that was just opened sends the reader back to page one.

## Continue reading

`GET /me/reading` lists the books in progress, last read first, each with a short summary and its cover link. `?status=finished` lists the finished ones.

## Bookmarks

A bookmark is a place with an optional `note` and `quote`.

```sh Mark a place
curl localhost:8000/library/books/1/bookmarks \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
       "percent": 0.42,
       "quote": "It is a truth universally acknowledged",
       "note": "The first ball"}'
```

```json 201 Created
{
  "id": 1,
  "book_id": 1,
  "locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
  "percent": 0.42,
  "quote": "It is a truth universally acknowledged",
  "note": "The first ball",
  ...
}
```

`GET` on the same address lists them, ordered by `percent`.

To change one, `PUT` to `/library/books/1/bookmarks/1`. `note` is required, and a `quote` that you leave out stays. The place cannot change: delete the bookmark and make a new one.

```sh Change the note
curl -X PUT localhost:8000/library/books/1/bookmarks/1 \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"note": "Read this again"}'
```

The limit is 1,000 bookmarks for each user in one book. Past it you get `422`. See [bookmarks](../../../../docs/reference/library.md#bookmarks).
