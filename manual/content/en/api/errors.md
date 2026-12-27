# Errors and limits

One shape for errors, a short table of what to do about each code, and how to name a request so the owner can find it in the log.

## The shape

An error has a status code and, almost always, this body:

```json 404 Not Found
{
  "error": "book not found"
}
```

Act on the status code. The text is for people and may change.

An address or method that does not exist is the exception. It answers `404` or `405` in plain text. Do not expect JSON from every error: a proxy in between has its own.

## The codes

| Code | Means | Your client should |
|---|---|---|
| `400` | the request is wrong | fix it, do not retry |
| `401` | no token, or it is dead | sign in again |
| `403` | you may not, or `X-Museion-Client` is missing | do not retry |
| `404` | no such thing, or it is someone else's | drop it from your list |
| `409` | it clashes: name taken, still in use, already running | tell the user |
| `413` | too large | send less |
| `415` | unsupported file | skip the file |
| `422` | you reached a limit | tell the user |
| `429` | too fast, or too many failed logins | wait `Retry-After` |
| `500` | the server failed | try later, report it |
| `503` | busy, or stopping | wait, honour `Retry-After` if present |
| `507` | disk or library full | stop uploading |

One trap: `POST /auth/password` answers `401` when the **current password** is wrong. Your session is fine, so do not sign the user out.

## Strict bodies

A JSON body is at most 1 MiB. A field that the route does not know is refused, so a typo cannot pass in silence:

```sh A misspelled field
curl -X PUT localhost:8000/library/books/1 \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"titel": "x"}'
```

```json 400 Bad Request
{
  "error": "invalid JSON body"
}
```

And mind that a `PUT` on a book, author, genre, publisher or series replaces it: a field you leave out is cleared.

## Waiting

Retry `429` and `503` after the number of seconds in `Retry-After`, and give up after a few tries. Retry `GET` freely. Before you repeat a `POST`, check that the first one did not work. An upload is safe to repeat: the second time it answers `duplicate`.

The server has 10 seconds to answer most requests. Uploads, book files and scans get longer.

## Request ids

Every answer has an `X-Request-ID` header, and the server's log has the same value. Put it in your bug reports.

You can choose it yourself, with up to 64 letters, digits and `-`:

```sh Name a request
curl -i localhost:8000/auth/me \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Request-ID: my-app-42"
```

```text 200 OK
X-Request-Id: my-app-42
```

The log line then ends with `request_id=my-app-42`.

## Limits worth knowing

| What | Limit |
|---|---|
| `limit` in a list | 200 |
| progress saves | 2 a second |
| collections per user | 500 |
| books in a collection | 10,000 |
| bookmarks per book | 1,000 |

The full list of routes, with the errors of each, is in [Routes](../../../../docs/reference/routes.md). Every field is in `/openapi.yaml`, which your own server gives to anyone who asks.
