# Auth

This page covers accounts, passwords, sessions and roles. It is for whoever runs the server or writes a client for it.

The routes are in [Routes](routes.md), and the exact fields in [`api/openapi.yaml`](../../api/openapi.yaml).

## Accounts

- Usernames are lowercased and trimmed. They have 4 to 64 characters: `a`–`z`, `0`–`9`, `_`, `.` and `-`. No accents or other special characters.
- Email addresses are lowercased and trimmed, have 10 to 254 bytes and must be a plain address.
- Each username and each email address can be used once.

## Passwords

- A password has 6 to 256 characters, with a letter, a digit and a symbol.
- It is hashed with argon2id, tuned for small machines (19 MiB per hash).
- The server makes at most 2 password hashes at once. A request that waits over 5 seconds for its turn gets `503` with `Retry-After`.
- Login spends the same hashing work on unknown usernames, so they can't be discovered by timing.
- Changing the password (`POST /auth/password`, with the current one) ends every other session of the user. [Signed links](#signed-links) that already exist still work until they expire.

## Sessions and cookies

- Login returns a random opaque token. Send it as `Authorization: Bearer <token>`.
- The token is valid for the session length in the [server options](settings.md), **3 hours** by default. Changing the length affects new sessions only.
- Only the SHA-256 of the token is stored.
- A session renews when it is used and less than half its lifetime remains, up to 30 days after login.
- `POST /auth/logout` ends one session. `DELETE /auth/sessions` ends all sessions of the user, this one included.

A browser can ask for the token in a **cookie** instead, with `"cookie": true` in the login.

- The cookie is `HttpOnly`, `Secure` and `SameSite=Strict`, so scripts cannot read it and other sites cannot use it. The token is then not in the answer.
- Requests with the cookie that are not a `GET` or `HEAD` also need the header `X-Museion-Client`, with any value. Without it they answer `403`. A login that asks for a cookie needs it too.
- Browsers only keep the cookie over HTTPS or on `localhost`, so a login with `"cookie": true` from a page on plain HTTP answers `400`.
- If a request has a bearer token, the server uses it and not the cookie. A logout with a bearer token ends that session and leaves the cookie alone.

## Signed links

The answers that show books (book lists and books, collections, favorites and "Continue reading") have links to the file, cover and comic pages of each book. A link works without a token, so a browser can use it in an image or a download.

- A link is for one user, one book and one kind of resource.
- It expires between 1 and 2 hours after it was made.
- It stops working at once if the user is disabled or deleted, or if the book is deleted.

## Lockout

- After `login_max_attempts` failed logins (default 5) within `login_lockout_minutes` (default 15), login answers `429` with `Retry-After`, even with the right password.
- Failures are counted per username and per client IP. The IP limit is ten times the username limit.
- A successful login resets the username's count, not the IP's.
- The counts are kept in memory, so a restart clears them.
- Behind a reverse proxy, set `TRUSTED_PROXIES`, or all clients share the proxy's IP. See [Reverse proxies](configuration.md#reverse-proxies).

## First account

`museion install` creates this account itself, from your answers: see
[Compose](deployment.md#compose). By hand:

- The first account needs the setup token, so a stranger who finds a new server first can't become its `sudo`. Without it, `POST /auth/register` answers `403`.
- If `SETUP_TOKEN` is empty, the server makes a token and writes it to the log. That token is only in memory: each restart logs a new one. Set `SETUP_TOKEN` (at least 16 characters) when several instances share a database.
- Once an account exists, the token does nothing.
- Registration is closed by default. After the first account, `POST /auth/register` answers `403` unless sudo sets `registration_mode` to `open`.

## Roles

- There are two roles: `user` and `sudo`. A `user` can read the library. Only `sudo` can change it.
- The first registered user is `sudo`. A serializable transaction guards this, so two concurrent first registrations can't both win.
- `sudo` manages the accounts under [`/admin/users`](routes.md#user-management): adds people, also while registration is closed, changes roles, resets passwords, and disables or deletes users.
- Resetting a password ends all sessions of that user.
- **There is always at least one active sudo.** There can be several, but demoting, disabling or deleting the last one answers `409`.
- No sudo can disable or delete their own account.
- A disabled user can't log in and loses their sessions at once. Enabling the account lets them log in again.
- Deleting a user also deletes everything that is theirs: sessions, collections, favorites, bookmarks and reading progress.

## Audit log

Changes that `sudo` makes go to the **audit log**, `GET /admin/audit`.

It has:

- changes to accounts (which also go to the server log);
- changes to the [server options](settings.md) and the [storage settings](storage.md);
- file moves that sudo starts or cancels;
- cleanups that sudo starts.

It does not have scheduled cleanups, dry runs, edits of the catalog, uploads or scans, or requests that changed nothing.

Each entry has who did it, what, to whom and from which IP. It never has passwords or tokens. It keeps the names, also after the users are deleted. The server forgets an entry after 180 days.
