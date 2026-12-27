# Tokens and cookies

How your client proves who it is, how long that lasts, and what a web page on another address can and cannot do.

## Pick one

A program, a script or a mobile app should use the **token** from [your first request](index.md), sent as `Authorization: Bearer $TOKEN`.

A web page served from the same address as the server should ask for a **cookie**. Its scripts then never see the token, so they cannot leak it.

```sh Sign in for a cookie
curl -i -c jar localhost:8000/auth/login \
  -H "X-Museion-Client: my-app" \
  -d '{"username": "reader",
       "password": "Sample-pass-1!",
       "cookie": true}'
```

```text 200 OK
Set-Cookie: __Host-museion=24SSB...; Path=/;
  Expires=Sun, 27 Dec 2026 17:16:10 GMT;
  HttpOnly; Secure; SameSite=Strict

{"expires_at":"2026-12-27T17:16:10.10658Z"}
```

Over plain HTTP, browsers keep such a cookie only on `localhost`. So the server refuses a cookie login from any other `http://` page with `400`. Better than a login that seems to work and then does not.

## Send X-Museion-Client

With a cookie, every request that is not a `GET` or `HEAD` needs the header `X-Museion-Client`. Any value does. So does the login itself.

```sh Sign out without the header
curl -X POST localhost:8000/auth/logout -b jar
```

```json 403 Forbidden
{
  "error": "a request with the session cookie needs the header X-Museion-Client"
}
```

The reason: another site can make a browser send your cookie, but it cannot add this header. With a bearer token you do not need it. If a request has both, the token wins.

## Keep the session alive

A session lasts 3 hours, unless the owner chose another length. When you use it and less than half of that time remains, it is renewed, up to 30 days after login.

A renewed cookie is sent again. A token stays the same, and nothing in the answer tells you the new end. Do not stop using a token because `expires_at` has passed. Use it until you get `401`, then sign in again.

## End sessions

- `POST /auth/logout` ends this session.
- `DELETE /auth/sessions` ends all of yours, this one too.
- `POST /auth/password` changes your password and ends your other sessions.

Each answers `204`.

## Do not guess passwords

After 5 failed logins for a username within 15 minutes, the next login answers `429`, even with the right password. The owner can change both numbers.

```sh The sixth try
curl -i localhost:8000/auth/login \
  -d '{"username": "reader",
       "password": "Wrong-pass-1!"}'
```

```text 429 Too Many Requests
Retry-After: 900

{"error":"too many failed logins, try again later"}
```

Wait the number of seconds in `Retry-After`. There is a limit per client address too, ten times higher.

## A web page on another address

A browser blocks such a page unless the owner lists its origin in [`CORS_ORIGINS`](../../../../docs/reference/configuration.md). Then:

- Use a token. The cookie does not travel between sites.
- You can send `Authorization` and `Content-Type`, and no other header of your own.
- Your script cannot read `Retry-After` or `X-Request-ID`. Wait a fixed time after `429` or `503`.

Programs outside a browser can ignore all of this. More in [sessions and cookies](../../../../docs/reference/auth.md#sessions-and-cookies).
