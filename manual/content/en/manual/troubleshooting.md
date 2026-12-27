# When something is wrong

Find your symptom. If it is not here, ask the logs: `docker compose logs migrate server`.

## You cannot sign in from the phone

**Cause.** The address is not HTTPS. With the port closed, as it comes, the phone cannot reach the library at all. With it open over `http://`, sign-in answers that it needs HTTPS. A certificate that the phone does not trust also fails.

**Cure.** Follow [HTTPS and phones](https.md).

## Too many failed logins

**Cause.** Five wrong passwords for one name within 15 minutes, unless you changed those numbers. Now even the right one waits. If everyone is locked out at once, your reverse proxy is probably not in `TRUSTED_PROXIES`.

**Cure.** Wait, or run `docker compose restart server`, which forgets the counts. Then [name the proxy](https.md#name-the-proxy).

## An upload is refused as busy

**Cause.** Two uploads are already running, perhaps from another tab or person. The server answers with status 503.

**Cure.** Wait and press *Try again*. To allow more, raise `UPLOAD_MAX_CONCURRENT` in `.env` and run `docker compose up -d`.

## Not enough free disk space, or the library is full

**Cause.** Both are status 507. Museion keeps 1024 MB of the disk free, and a book needs twice its size while it is added. *The library is full* means that `LIBRARY_MAX_GB` is reached.

**Cure.** Free some space, raise the limit, or [move the books to S3](storage.md). Changes in `.env` need `docker compose up -d`.

## A book has no cover

**Cause.** The file has none, its image is broken, or the server gave up after failures. Or it is just not done yet.

**Cure.** See [A book without a cover](details.md#a-book-without-a-cover).

## The scan finds nothing

**Cause and cure**, by what the count says:

- *0 added, 0 already here, 0 failed*: `LIBRARY_PATHS` is empty, or the folder has no EPUB, PDF, CBZ or CBR files. Hidden files and links are passed over.
- *Failed* files: the path is wrong or not mounted, or the server may not read it. The log names it.
- *already here*: the books are in the library. All is well.

Check [the folder setup](folders.md#show-museion-the-folder), with the `:ro` line and the same path on both sides.

## The server does not start after an upgrade

**Cause.** `docker compose logs migrate server` tells. *Migrations behind* means that the database was not updated. *A migration which this version does not know* means that you went back to an older version. *Did not finish* means that a MySQL update broke halfway.

**Cure.** For the first, `docker compose up -d` runs the update. For the second, return to the newer version and [go back properly](upgrades.md#go-back). For the third, [restore the backup](backup.md#restore).

## S3 is not in use

**Cause.** The settings page says *Currently using local* and shows why: missing keys, a bucket that does not answer, or a wrong region or endpoint.

**Cure.** Fix the cause, run `docker compose up -d` if you changed `.env`, and press *Save storage* with *S3* chosen. Books added meanwhile are on the disk; [move them](storage.md#move-the-books).

## You forgot the only owner's password

There is no reset command and no reset email. What you can do, best first:

1. **Another Owner exists.** They press *Reset password* under *people*.
2. **You are still signed in somewhere.** Add a second Owner under *people*, sign in as them, and reset your own.
3. **Neither.** You must edit the database by hand. This is not a supported feature.

For the third, you need an account whose password you know. With SQLite, [back up](backup.md) first, then make that account an Owner, with its username in place of `reader`:

```sh
docker compose stop server
docker run --rm --volumes-from "$(docker compose ps -aq server)" alpine sh -c \
  "apk add --no-cache sqlite && sqlite3 /data/museion.db \"UPDATE users SET role='sudo' WHERE username='reader'\""
docker compose start server
```

Sign in as that account and reset the forgotten password under *people*.

No other account at all? In the same place, first run `UPDATE server_options SET registration_mode='open'`, start the server, register, then stop it and promote the new account. Close registration afterwards.

With PostgreSQL or MySQL, the same statements go through `psql` or `mysql` in the `db` container.
