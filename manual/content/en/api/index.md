# Your first request

Everything the web app does, your program can do too. The API speaks JSON over plain HTTP. In a few minutes you will sign in, list your books and sign out again.

You need a library running on `localhost:8000` and an account on it. All you use here is `curl`, and Go for the last part.

## Get a token

Send your username and password. The server answers with a token and the time it runs out.

```sh Ask for a token
curl -X POST localhost:8000/auth/login \
  -d '{"username": "reader",
       "password": "Sample-pass-1!"}'
```

```json 200 OK
{
  "token": "Q3VDK7...",
  "expires_at": "2026-12-27T16:52:43.923907Z"
}
```

Put the token in a variable, so you don't have to paste it every time.

```sh
TOKEN=Q3VDK7...
```

A token is a password for as long as it lives. Keep it out of your code and your logs.

## Use it

Send the token in the `Authorization` header, after the word `Bearer`. Start by asking who you are.

```sh Who am I?
curl localhost:8000/auth/me \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "server_name": "Museion",
  "id": 1,
  "username": "reader",
  "email": "reader@example.com",
  "role": "sudo",
  "created_at": "2026-12-27T13:52:41.83536Z"
}
```

A `role` of `sudo` may change the library. A `user` may only read it.

Now the books. Ask for the two newest ones.

```sh List the newest books
curl -G localhost:8000/library/books \
  -d sort=newest -d limit=2 \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "items": [
    {
      "id": 2,
      "title": "Moby-Dick",
      "authors": ["Herman Melville"],
      "format": "epub",
      ...
    },
    {
      "id": 1,
      "title": "Pride and Prejudice",
      "authors": ["Jane Austen"],
      "format": "epub",
      ...
    }
  ],
  "total": 2
}
```

Each book has more fields than these; we cut them to save room. Lists always look like this: `items` holds one page, and `total` counts every match. Use `limit` and `offset` to move through them. You can also [search and filter](../../../../docs/reference/routes.md#book-search).

Each book also comes with a `file_url`. It is a [signed link](../../../../docs/reference/auth.md#signed-links): for an hour or two it downloads the file without a token. So treat it like a secret too.

## When something goes wrong

Look at the status code first. The body then says what happened, in one field called `error`.

Three codes come up often. `400` means the request is wrong, such as a misspelled field or a number out of range. `401` means the server does not know who you are. `403` means it knows you, but you may not do this.

```sh A wrong password
curl -X POST localhost:8000/auth/login \
  -d '{"username": "reader",
       "password": "Wrong-pass-1!"}'
```

```json 401 Unauthorized
{
  "error": "invalid credentials"
}
```

```sh A request with no token
curl localhost:8000/auth/me
```

```json 401 Unauthorized
{
  "error": "missing bearer token"
}
```

Don't retry a failed login in a loop. After too many tries the server answers `429` and tells you how long to wait in `Retry-After`. Read about the [lockout](../../../../docs/reference/auth.md#lockout).

## How long a token lasts

A token lasts 3 hours, unless the owner of the server chose another length. Using it in the second half of its life renews it, up to 30 days after you signed in. When you get `401`, sign in again. The details are in [sessions](../../../../docs/reference/auth.md#sessions-and-cookies).

## Sign out

When you are done, end the session. Don't leave a token alive that nobody needs.

```sh Sign out
curl -i -X POST localhost:8000/auth/logout \
  -H "Authorization: Bearer $TOKEN"
```

```text 204 No Content
(no body)
```

The token is dead now.

```sh Try it again
curl localhost:8000/auth/me \
  -H "Authorization: Bearer $TOKEN"
```

```json 401 Unauthorized
{
  "error": "invalid or expired token"
}
```

Did a token leak, or did you lose a laptop? `DELETE /auth/sessions` ends every session you have, at once.

## The same in Go

Here is the whole trip as one program: sign in, print the newest titles, sign out. It needs only the standard library. One function, `call`, does every request, so status codes are checked in one place.

Each request has a timeout, so a silent server cannot hang your program. The `defer` signs you out even if listing the books fails.

```go main.go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"
)

const server = "http://localhost:8000"

var client = &http.Client{Timeout: 15 * time.Second}

// call sends one request. It decodes the answer into out,
// if there is one to decode.
func call(method, path, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, server+path, body)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode >= 300 {
		var failure struct {
			Error string `json:"error"`
		}
		// A proxy in between may not answer in JSON.
		_ = json.NewDecoder(res.Body).Decode(&failure)
		return fmt.Errorf("%s %s: %s %s",
			method, path, res.Status, failure.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func run() error {
	login := map[string]string{
		"username": os.Getenv("MUSEION_USER"),
		"password": os.Getenv("MUSEION_PASSWORD"),
	}
	var session struct {
		Token string `json:"token"`
	}
	err := call("POST", "/auth/login", "", login, &session)
	if err != nil {
		return err
	}
	defer func() {
		err := call("POST", "/auth/logout", session.Token, nil, nil)
		if err != nil {
			log.Println(err)
		}
	}()

	var books struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
	}
	err = call("GET", "/library/books?sort=newest&limit=10",
		session.Token, nil, &books)
	if err != nil {
		return err
	}
	for _, book := range books.Items {
		fmt.Println(book.Title)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
```

Save it as `main.go` and run it with your own account. The password comes from the environment, not from the code.

```sh Run it
export MUSEION_USER=reader
read -rs MUSEION_PASSWORD && export MUSEION_PASSWORD
go run main.go
```

```text
Moby-Dick
Pride and Prejudice
```

The second line waits for you to type the password, and does not show it.

## Where to go next

See every route under [auth](../../../../docs/reference/routes.md#auth) and [the library](../../../../docs/reference/routes.md#library). For each field, ask your own server for `/openapi.yaml`.
