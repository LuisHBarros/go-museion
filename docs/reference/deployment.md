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
If it stops half way, run it again and give the same folder to continue. It takes the
keyboard and the mouse; for a screen reader, run it with `ACCESSIBLE=1`.

It writes `compose.yaml`, the files of a database and of RustFS in containers, a
`compose.override.yaml` when your answers need one, and `.env`. `.env` holds the secrets:
keep it private, and keep a copy with the backup. The rest of this section does the same by
hand.

[`compose.yaml`](../../compose.yaml) runs SQLite. Each release has the compose files
attached. Start the server with:

```sh
docker compose up -d
docker compose logs server   # has the setup token for the first account
```

The first account becomes `sudo` and needs a setup token to register. Set `SETUP_TOKEN`
to choose it. Otherwise the server makes one at each start and logs it, until an account
exists. See [Auth](auth.md).

For a database server, download its file as well
([`compose.postgres.yaml`](../../compose.postgres.yaml) or
[`compose.mysql.yaml`](../../compose.mysql.yaml)), set `DB_PASSWORD` in `.env` and pass
both files to every command:

```sh
docker compose -f compose.yaml -f compose.postgres.yaml up -d   # or compose.mysql.yaml
```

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
# 172.18.0.1 -> TRUSTED_PROXIES=172.18.0.1/32
```

Do this only while `MUSEION_BIND` is `127.0.0.1`. Otherwise other machines can come
in through the same gateway, and choose their address. See
[Reverse proxies](configuration.md#reverse-proxies).

## Upgrades

Only the latest release gets fixes: there are no patches for older versions. The tag of
a version, such as `1.4.2`, never moves.

[Back up](backup.md#backup) first, then:

```sh
docker compose pull && docker compose up -d
```

In a folder that the installer made, first set `MUSEION_VERSION` in `.env` and replace
`compose.yaml` (and those of the database and of RustFS) by those of the new release, but
not `compose.override.yaml`.

`migrate` runs before the new server starts. If it fails, `docker compose logs migrate`
says why, and the new version does not serve requests. The server never migrates by
itself: it refuses to start if a migration is missing, or if the database has one that
it does not know.

To go back to an older version, [restore](backup.md#restore) the backup, or roll the new
migrations back, which deletes what they added. Do that with the server stopped and
**before** changing `MUSEION_VERSION`: only the new version knows its migrations. `N` is
how many the release notes list, added up over the releases you go back:

```sh
docker compose stop server
docker compose run --rm migrate migrate down N
```

Then set the older `MUSEION_VERSION` and run `docker compose up -d`.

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

On Ctrl-C or `SIGTERM` the server stops a running scan and gives open requests up to 10
seconds to finish.
