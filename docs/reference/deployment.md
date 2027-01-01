# Deployment

This page shows how to run the server from its Docker image, put TLS in front of it and
upgrade it. Read it if you run a server.

The image, `ghcr.io/luishbarros/go-museion`, is distroless, for `amd64` and
`arm64`, and runs as a non-root user. All its data is in the `/data` volume.

| Tag        | Moves                        | For               |
|------------|------------------------------|-------------------|
| `1.4.2`    | never                        | Production        |
| `1.4`, `1` | with each patch or minor     | Automatic updates |
| `latest`   | with each stable release     | Trying it out     |
| `edge`     | with each push to `master`   | Testing           |

Before 1.0 there is no `0` tag, and a minor version may break the API.

## Compose

`museion install`, the binary of a release run on the server's machine (Linux), sets this
up from questions in the terminal. It asks for a folder, the database (SQLite, or
PostgreSQL or MySQL, new or existing), the data (a volume or a folder), where the books go
(with that data, or in object storage with the S3 API: [RustFS](https://rustfs.com), which
is recommended and which it can start for you, Amazon S3 or another service), a folder to
import from, the port, whether an HTTPS proxy runs on this machine, and the administrator
account. After you confirm, it writes the files, starts the server and creates the account.
If it stops half way, run it again and give the same folder to continue: it reads `.env`
through Docker Compose, so quotes, `export` and variables work. Keep each value on one line:
the installer can damage one that runs over several. If Compose cannot read the files, the
installer changes nothing and offers to run `docker compose config --quiet` to show why; that
message may show a password from `.env`. The installer takes the keyboard and the mouse; for a
screen reader, run it with `ACCESSIBLE=1`.

It writes `compose.yaml`, the files of a database and of RustFS in containers, a
`compose.override.yaml` when your answers need one, and `.env`. `.env` holds the secrets:
keep it private, and keep a copy with the backup. The rest of this section does the same by
hand.

[`compose.yaml`](../../compose.yaml) runs SQLite. Each release has the compose files
attached. Start the server, and find the setup token for the first account in its log:

```sh
docker compose up -d
docker compose logs server
```

The first account becomes `sudo` and needs a setup token to register. Set `SETUP_TOKEN`
to choose it. Otherwise the server makes one at each start and logs it, until an account
exists. See [Auth](auth.md).

For a database server, download its file as well
([`compose.postgres.yaml`](../../compose.postgres.yaml) or
[`compose.mysql.yaml`](../../compose.mysql.yaml)), set `DB_PASSWORD` in `.env` and pass
both files to every command. For PostgreSQL:

```sh
docker compose -f compose.yaml -f compose.postgres.yaml up -d
```

For MySQL, write `compose.mysql.yaml` in place of `compose.postgres.yaml`.

For object storage next to the server,
[`compose.rustfs.yaml`](../../compose.rustfs.yaml) adds [RustFS](https://rustfs.com) and a
container that makes the bucket `museion`. The image is about 1.1 GB, and no port of it is
published. Set `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` in `.env`, which become its
keys, add the file, and then make S3 active in the web app, with the bucket `museion`, the
endpoint `http://rustfs:9000` and `path_style` (see [Storage](storage.md)):

```sh
docker compose -f compose.yaml -f compose.rustfs.yaml up -d
```

The containers reach the machine that runs them as `host.docker.internal`: give that name,
not `localhost`, for a database or an object storage on the same machine. It must accept
connections from Docker containers, not only on `127.0.0.1`.

Settings go in a `.env` file next to it:

| Variable          | Default     | Description                                      |
|-------------------|-------------|--------------------------------------------------|
| `MUSEION_VERSION` | `latest`    | Image tag. Set a full version in production      |
| `MUSEION_BIND`    | `127.0.0.1` | Address to listen on                             |
| `MUSEION_PORT`    | `8000`      | Port to listen on                                |
| `DB_PASSWORD`     | —           | Password of the database server; not for SQLite  |
| `MUSEION_RUSTFS_DATA` | `rustfs` | Volume or folder of the data of RustFS          |
| `MUSEION_RUSTFS_USER` | `10001:10001` | User of RustFS; it must own that folder    |

`SETUP_TOKEN`, `TRUSTED_PROXIES`, `CORS_ORIGINS`, `UPLOAD_MAX_MB`, `UPLOAD_MAX_CONCURRENT`,
`MIN_FREE_DISK_MB`, `LIBRARY_MAX_GB`, `LIBRARY_PATHS`, `SCAN_INTERVAL`, `LOG_FORMAT`,
`LOG_LEVEL` and `METRICS_ADDR` work as in [Configuration](configuration.md). So do
`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_REGION`, for S3. The compose files
do not pass other variables to the server, such as `AWS_PROFILE`. They set the rest.

To import a folder, mount it read-only in a `compose.override.yaml`, which survives
an update of `compose.yaml`, and set `LIBRARY_PATHS=/library`. With `-f`, pass this
file too.

```yaml
services:
  server:
    volumes: ["/path/to/books:/library:ro"]
```

## TLS

The server speaks plain HTTP and, with compose, only this machine can connect. Put a
reverse proxy of your choice in front. Any will do that:

- has a certificate that the browsers trust, and answers on HTTPS;
- passes the requests to `127.0.0.1:8000`;
- sets `X-Forwarded-For`, or adds the address of the client to it;
- is named in `TRUSTED_PROXIES`, or all clients share one login lockout;
- accepts request bodies as large as your largest book, and slow requests.

As an example, this is the whole configuration of [Caddy](https://caddyserver.com) on the
same machine, which gets the certificate by itself:

```
books.example.com {
    reverse_proxy 127.0.0.1:8000
}
```

For `TRUSTED_PROXIES`, the container sees a proxy on the same machine with the address of
the gateway of its Docker network:

```sh
docker inspect -f '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' $(docker compose ps -q server)
```

If it prints `172.18.0.1`, set `TRUSTED_PROXIES=172.18.0.1/32`.

Do this only while `MUSEION_BIND` is `127.0.0.1`. Otherwise other machines can come
in through the same gateway, and choose their address. See
[Reverse proxies](configuration.md#reverse-proxies).

## Upgrades

Only the latest release gets fixes: there are no patches for older versions. The tag of
a version, such as `1.4.2`, never moves.

- A folder that `museion install` made: [use `museion update`](#with-museion-update).
- Any other installation: [upgrade by hand](#by-hand).

### With museion update

`museion update` brings the folder to the version of the program that runs it. On the
server's machine, not in the container, download the program of the new release and run it.
On arm64, set `bin` to `museion-linux-arm64`:

```sh
url=https://github.com/LuisHBarros/go-museion/releases/latest/download
bin=museion-linux-amd64
curl -fLO $url/$bin -fLO $url/SHA256SUMS &&
  sha256sum -c --ignore-missing SHA256SUMS &&
  chmod +x $bin &&
  ./$bin update
```

It asks for the folder, and changes nothing until you confirm. It downloads the images while
the old server runs. Then it stops the server, copies the database, `.env` and the compose
files to `update-backups/<from>-to-<to>-<time>/` in the folder, and starts the new version.

- The backup has only the database, not the books. It does not have a database on a server
  that the installer did not start: [back that up](backup.md#backup) yourself first.
- It replaces the compose files of museion, but not `compose.override.yaml`, and in `.env` it
  changes only `MUSEION_VERSION`. Keep your own changes in the override.
- If the new version does not start, the server can stay down. Run the program again to
  finish the update, or [go back](#go-back-with-the-backup-of-an-update).
- It never removes a finished backup. Each one has the secrets of `.env`: keep it private.
- What it cannot update it refuses, and says why: for example a `MUSEION_VERSION` that is not
  exact, such as `latest`, or a new major version of PostgreSQL or MySQL.
- If Compose cannot read the files, the update changes nothing and offers to run
  `docker compose config --quiet` to show why; that message may show a password from `.env`.

If the update is killed, by a power cut or `kill -9`, the server can stay stopped, and a
folder whose name ends in `.partial` can stay in `update-backups/`. That is not a complete
backup: never restore it. Run `museion update` again or, if `.env` still has the old version,
start the server with `docker compose up -d`. Then delete the `.partial` folder, which can
have secrets.

### Go back with the backup of an update

This puts the database back as it was before the update: what changed since is lost. Books
are not in the backup: those added since are no longer in the library, though their files
stay. Those deleted since are listed again, but their files are not put back. An uploaded or
scanned book does not open, and can have no cover, until you restore its files from your own
backup of the books. A new scan does not repair a scanned book, even if the original is still
in its folder: it skips a book that is listed. [Restore](backup.md#restore) explains how to
use such a backup, but do not run its commands as they are for this: they replace all files,
and the database too.

Use the folder that `museion update` named. If it named more than one, use the one that it
says is from before all updates. The database in it is `museion.db` for SQLite, with a
`-journal`, `-wal` or `-shm` file only if the server had left one, and `museion.sql` for
PostgreSQL and MySQL. There is none for a database server that the installer did not start,
or if there was no database yet.

If a command fails, do not go on: fix the cause and run the same block again. First stop the
server and put `.env` and the compose files back. Set the two paths to the folder of the
installation and to the backup in it:

```sh
cd /path/to/museion
backup=update-backups/1.4.2-to-1.5.0-20260102T150405Z
(
  set -e
  test -f "$backup/.env"
  docker compose stop server migrate
  cp "$backup/.env" "$backup"/compose*.yaml .
)
```

If `COMPOSE_FILE` in `.env` lists other files of yours, copy them back too. Those from outside
the folder are under `outside/` in the backup, with their whole path. Do not copy the whole
backup: a hidden `.museion-update.json` in it is the record of an earlier update that did not
finish, and must not get into the folder of the installation.

Then put the database back, with the block for yours.

For SQLite, set `db` to the whole path of `DB_NAME` if your override changes it. The block also
removes the `-journal`, `-wal` and `-shm` files of the newer database, which would damage this
one:

```sh
(
  set -e
  db=/data/museion.db
  test -s "$backup/museion.db"
  docker compose create server
  server=$(docker compose ps -aq server)
  user=$(docker inspect -f '{{.Config.User}}' "$server")
  docker run --rm --volumes-from "$server" -v "$PWD/$backup:/backup:ro" alpine sh -ec '
    case $2 in nonroot*) user=65532:65532 ;; *) user=$2 ;; esac
    cp /backup/museion.db "$1.new"
    chown "$user" "$1.new"
    rm -f "$1-journal" "$1-wal" "$1-shm"
    for end in -journal -wal -shm; do
      if [ -e "/backup/museion.db$end" ]; then
        cp "/backup/museion.db$end" "$1$end"
        chown "$user" "$1$end"
      fi
    done
    mv "$1.new" "$1"' sh "$db" "$user"
)
```

For PostgreSQL:

```sh
(
  set -e
  test -s "$backup/museion.sql"
  docker compose up -d --wait db
  docker compose exec -T db sh -c '
    dropdb -U museion --if-exists --force museion &&
    createdb -U museion museion &&
    psql -U museion -q -o /dev/null -v ON_ERROR_STOP=1 museion' < "$backup/museion.sql"
)
```

For MySQL:

```sh
(
  set -e
  test -s "$backup/museion.sql"
  docker compose up -d --wait db
  docker compose exec -T db sh -c '
    export MYSQL_PWD=$MYSQL_PASSWORD
    mysql -u museion -e "DROP DATABASE IF EXISTS museion; CREATE DATABASE museion" &&
    mysql -u museion museion' < "$backup/museion.sql"
)
```

For a database server of your own, restore your own backup there. Then start the server:

```sh
docker compose up -d
```

Do this before you run `museion install` or `museion update` again: with the server stopped,
they can take the installation for one whose update did not finish.

If `cleanup_interval_hours` was on, set it to `0` now, or the cleanup deletes the files of the
books added since the backup: see [Restore](backup.md#restore).

### By hand

[Back up](backup.md#backup) first. If `.env` has an exact `MUSEION_VERSION`, set it to the new
one. Then:

```sh
docker compose pull && docker compose up -d
```

In a folder of the installer that `museion update` refuses, also replace `compose.yaml` (and
those of the database and of RustFS) by those of the new release before that, but not
`compose.override.yaml`. Do not change the major version of PostgreSQL or MySQL in this way:
the new one cannot read the data of the old one, which has to be moved with a dump.

### Migrations

`migrate` runs before the new server starts. If it fails, `docker compose logs migrate`
says why, and the new version does not serve requests. The server never migrates by
itself: it refuses to start if a migration is missing, or if the database has one that
it does not know.

To go back to an older version, restore the backup, [your own](backup.md#restore) or
[that of `museion update`](#go-back-with-the-backup-of-an-update), or roll the new
migrations back, which deletes what they added. Do that with the server stopped and
**before** changing `MUSEION_VERSION`: only the new version knows its migrations. `N` is
how many the release notes list, added up over the releases you go back:

```sh
docker compose stop server
docker compose run --rm migrate migrate down N
```

Then set the older `MUSEION_VERSION`, in a folder of the installer also put the older compose
files back, and run `docker compose up -d`.

MySQL cannot undo a migration that fails halfway, or that a power cut stops: the schema
stays half changed. The server and every later `migrate up` or `down` then refuse with
`migration 0011 did not finish: restore the backup` (with the number of that migration).
Do that before you try again, unless `migrate` is still running. Stopping the containers
does not cause this: on MySQL, a migration file that has started runs to its end, and
compose gives it 10 minutes. SQLite and PostgreSQL undo the whole migration, so there is
nothing to restore.

## Commands

The program in the image takes these commands. It reads the same
[configuration](configuration.md) for each one.

| Command              | Does                                                        |
|----------------------|-------------------------------------------------------------|
| none                 | Serves the API and the web app                              |
| `migrate up`         | Applies every pending migration                             |
| `migrate down [N]`   | Rolls back the last `N` migrations, 1 by default            |
| `migrate status`     | Lists the migrations                                        |
| `healthcheck`        | Exits 0 if the server on this machine and its database answer |
| `version`            | Prints the version, commit and build date                   |

`install` and `update` are not for the container. Run them on the server's machine, with the
program of a release: see [Compose](#compose) and [Upgrades](#upgrades).

On Ctrl-C or `SIGTERM` the server stops a running scan and gives open requests up to 10
seconds to finish.
