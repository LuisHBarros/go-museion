# Change a route

A checklist, shown on one small route: `PUT /library/books/{id}/favorite`. Do the steps in order and the tests will find what you forgot.

## 1. Handler

In `collections/favorites_handler.go`. It reads the input, calls the service and answers:

```go
func (h *Handler) addFavorite(w http.ResponseWriter, r *http.Request, userID int64) {
	if bookID, ok := httpjson.PathID(w, r, "id"); ok {
		h.done(w, r, h.svc.AddFavorite(r.Context(), userID, bookID))
	}
}
```

`done` answers `204`, or lets `fail` turn the error into a status. A new error needs its case there, or the client gets a `500`.

For a JSON body, use `httpjson.Decode`. Make each required field a pointer and answer `400` when it is nil, so that `{}` cannot erase anything.

## 2. Service

In `collections/favorites.go`. Rules and SQL live below the handler. Adding the same favorite twice succeeds, and a missing book gives `ErrBookNotFound`.

## 3. Register and guard

Add the pattern to the map in `Routes`:

```go
"PUT /library/books/{id}/favorite":        h.addFavorite,
```

The module wraps everything in the guard it is given, and `newApp` passes `authHandler.RequireLibrary`. A route that only the owner may call needs `requireSudo` instead.

## 4. The specification

`api/openapi.yaml` is written by hand:

```yaml
/library/books/{id}/favorite:
  put:
    operationId: addFavorite
    responses:
      "204": {description: "It is one now, also if it already was."}
      "404": {$ref: "#/components/responses/NotFound"}
```

List every status the route can answer. `TestSpecificationHasEveryRoute` fails for a route that is missing, and `TestEveryRouteIsGuarded` reads from this file who may call it. For an owner's route, `403` must refer to `Forbidden`, or the role is not checked.

The web app's types come from this file. Regenerate them and commit the result, or `make web-check` fails:

```sh
cd web
npm ci --prefix tools
npm run types
```

## 5. The two test tables

In `openapi_test.go`, add a line to `TestEveryAnswerIsAsDescribed`:

```go
{"PUT /library/books/1/favorite", 204},
```

If the route takes JSON, also add a body with **every** field to `fullBodies` in `required_test.go`. `TestRequiredFieldsAreRequired` then leaves out one field at a time and compares with the `required` list of the specification.

## 6. Documents and Bruno

- Add the route to its table in [Routes](../../../../docs/reference/routes.md).
- Add a request under `bruno/`, here `bruno/favorites/Add favorite.bru`.

`make manual-check` fails if the table and the specification disagree. Nothing checks the Bruno request: you are the test.

## 7. Audit log

A change that only the owner can make is written to the audit log, unless the path is under `/library/`. Call `Audit` from `auth/api` inside the transaction of the change, as `settings` does:

```go
return authapi.Audit(ctx, tx, s.dialect, actionSetOptions, strings.Join(changed, ", "))
```

Never put a secret in the detail. `TestEveryAnswerIsAsDescribed` counts the entries, so a missing one fails. A favorite belongs to one user, so it has none.

## Check it

```sh
go test . ./internal/modules/collections -race
make lint
```

Both should pass before you [send the change](contributing.md).
