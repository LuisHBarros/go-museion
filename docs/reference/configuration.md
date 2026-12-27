# Configuration

This page lists the environment variables of the server, its limits and how it works
behind a reverse proxy. Read it if you run a server.

## Environment variables

The server reads the environment and the `.env` file in its working directory, or
`.env.example` when there is no `.env`. Environment variables win over the file. An
invalid number, duration, list of proxies, log format or log level stops the server at
startup.

The defaults below are those of the program. The image sets `PORT`, `DATA_DIR=/data`,
`DB_DRIVER=sqlite` and `DB_NAME=/data/museion.db`, and
[`.env.example`](../../.env.example) has example values of its own, such as
`CORS_ORIGINS=http://localhost:3000`. With Docker Compose, see also
[Deployment](deployment.md#compose).

| Variable        | Default  | Description                                            |
|-----------------|----------|--------------------------------------------------------|
| `PORT`          | `8000`   | HTTP port                                              |
| `DB_DRIVER`     | —        | `sqlite`, `postgres` (or `postgresql`) or `mysql`      |
| `DB_HOST`       | —        | Database host (not for SQLite)                         |
| `DB_PORT`       | —        | Database port (not for SQLite)                         |
| `DB_NAME`       | —        | Database name; for SQLite, the file path               |
| `DB_USER`       | —        | Database user (not for SQLite)                         |
| `DB_PASSWORD`   | —        | Database password (not for SQLite)                     |
| `SETUP_TOKEN`   | empty    | What the first account needs to register, at least 16 characters; empty = the server makes one and logs it |
| `CORS_ORIGINS`  | empty    | Allowed browser origins, comma-separated; empty = off  |
| `TRUSTED_PROXIES` | empty  | Comma-separated CIDRs of trusted reverse proxies       |
| `DATA_DIR`      | `./data` | Local backend, and temp files (always needed)          |
| `UPLOAD_MAX_MB` | `1024`   | Maximum size of one book file, 1 to 1048576; default and ceiling of `upload_max_mb` |
| `UPLOAD_MAX_CONCURRENT` | `2` | Uploads at once, 1 to 1000; one more gets `503`     |
| `MIN_FREE_DISK_MB` | `1024` | Free space to keep in `DATA_DIR`; a book that would use it gets `507`, and a move to local storage ends as `failed`. On local storage a book needs twice its size while it is added |
| `LIBRARY_MAX_GB` | `0`     | Maximum size of all books; over it, `507`; `0` = no limit |
| `LIBRARY_PATHS` | empty    | Folders to import from, comma-separated (read only)    |
| `SCAN_INTERVAL` | `0`      | Time between scans, e.g. `6h`, at least `1m`; `0` disables; default of `scan_interval_minutes` |
| `LOG_FORMAT`    | `text`   | `text` or `json`                                       |
| `LOG_LEVEL`     | `info`   | `debug`, `info`, `warn` or `error`                     |
| `METRICS_ADDR`  | empty    | Address of `GET /metrics`, e.g. `:9090`; empty = off. See [Monitoring](monitoring.md#metrics) |

For S3, the server reads the standard AWS variables (also from `.env`):
`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_REGION`, `AWS_PROFILE`, or
an IAM role. The bucket, endpoint and prefix are not variables: `sudo` sets them
through [`/settings/storage`](storage.md). `DATA_DIR` is needed with S3 too:
uploads are staged in `DATA_DIR/tmp`.

The PostgreSQL driver also reads the standard `PG` variables, such as `PGSSLMODE`, for
what the `DB_` variables do not set. The compose files do not pass them.

The `TEST_` variables are only for the tests: see [Development](development.md).

Everything else that can change at runtime is in the
[server options](settings.md). Database settings, `SETUP_TOKEN`, `CORS_ORIGINS`, S3
credentials, `DATA_DIR` and `LIBRARY_PATHS` stay in the environment only:
they are needed before the database opens, are secret, or are host paths.

## Limits

Besides the variables above, the server makes at most 2 password hashes and reads 4
comics at once, and `comic_memory_mb` of the [server options](settings.md) bounds
the memory of comic pages. A request that waits over 5 seconds for its turn gets `503`
with `Retry-After`. With many uploads at once, the largest cover allowed takes the server
to about 500 MB of memory, however many clients there are. `make loadtest` checks that
the peak stays under 700 MB.

## Reverse proxies

With the default [server options](settings.md), five failures lock one username and 50
failures lock an IP, for the same sliding window of 15 minutes. A locked login gets `429`
with `Retry-After`. The server keeps the count in memory, so a restart clears it.

Without configuration, clients behind a reverse proxy share its IP limit. Set
`TRUSTED_PROXIES` to a comma-separated list of proxy CIDRs (for example
`127.0.0.1/32,::1/128`). Only list proxies that set or append the connecting address to
`X-Forwarded-For`. The server trusts this header only from those networks and uses the
first untrusted IP from the right. An empty list (default) uses the connection address.
