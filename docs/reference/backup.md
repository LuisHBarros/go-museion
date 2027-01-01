# Backup and restore

This page shows how to copy all the data of a server that runs with Docker Compose, and
how to put it back. Read it if you run a server.

CI runs the commands of both sections with [`scripts/smoke.sh`](../../scripts/smoke.sh),
on SQLite, PostgreSQL and MySQL.

## Backup

With PostgreSQL or MySQL, first make every command below use both compose files:
`export COMPOSE_FILE=compose.yaml:compose.postgres.yaml`, or `compose.mysql.yaml`. Add
your `compose.override.yaml` to the list if you have one. A folder that the installer
made needs no `export`: its `.env` already names the files, and the export would
override it.

Stop the server, as a copy of a SQLite file in use can be broken, and copy the `data`
volume:

```sh
docker compose stop server
docker run --rm --volumes-from "$(docker compose ps -aq server)" -v "$PWD:/backup" \
  alpine tar czf /backup/museion-data.tar.gz -C /data .
```

SQLite is in that volume. The other databases need a dump as well. The last command prints
nothing if the dump was cut short.

For PostgreSQL:

```sh
docker compose exec -T db pg_dump -U museion museion > museion.sql
grep -i 'dump complete' museion.sql
```

For MySQL:

```sh
docker compose exec -T db \
  sh -c 'MYSQL_PWD=$MYSQL_PASSWORD mysqldump --no-tablespaces -u museion museion' > museion.sql
grep -i 'dump complete' museion.sql
```

Start it again:

```sh
docker compose start server
```

With S3, the books are not in the volume: back up the bucket too, or turn on its
versioning. Keep a copy of `.env` and the compose files with the backup.

## Restore

This replaces the whole library with the one of the backup. Always restore the database
**and** the files of the same day: a database that is older than its files, or newer, no
longer matches them. Try it once on another machine before you need it.

Go to the folder with the backup, the compose files and `.env`, and set `COMPOSE_FILE` as
for the backup. To go back to an older version, set its `MUSEION_VERSION` now. Then
replace the files, which with SQLite include the database. On a new machine, the second
command makes the volume:

```sh
docker compose stop server
docker compose create server
docker run --rm --volumes-from "$(docker compose ps -aq server)" -v "$PWD:/backup" alpine sh -c '
  tar tzf /backup/museion-data.tar.gz > /dev/null &&
  find /data -mindepth 1 -delete &&
  tar xzf /backup/museion-data.tar.gz -C /data'
```

Load the dump into a new database. The tables of the old one would be in its way.

For PostgreSQL:

```sh
docker compose up -d --wait db
docker compose exec -T db sh -c '
  dropdb -U museion --if-exists --force museion &&
  createdb -U museion museion &&
  psql -U museion -q -o /dev/null -v ON_ERROR_STOP=1 museion' < museion.sql
```

For MySQL:

```sh
docker compose up -d --wait db
docker compose exec -T db sh -c '
  export MYSQL_PWD=$MYSQL_PASSWORD
  mysql -u museion -e "DROP DATABASE IF EXISTS museion; CREATE DATABASE museion" &&
  mysql -u museion museion' < museion.sql
```

If a command failed, do not go on: fix it and run it again. Then start the server, which
first applies the migrations that are newer than the backup:

```sh
docker compose up -d
```

If `cleanup_interval_hours` was on when you made the backup, set it to `0` now, in the
[server options](settings.md). It is saved in the database, so setting it before the
restore does nothing. The cleanup deletes the files that the restored database does not
know, such as the books that a bucket got after the backup. The first one comes a whole
interval after the start, which is at least an hour. Turn it on again once you have
copied the files that you want to keep.

With S3, also bring back the objects that were deleted since, from the backup of the
bucket or from its versions. The rest is the same.

## Backing up RustFS

With `compose.rustfs.yaml`, the bucket is RustFS's volume or folder. Copy it at the same
time as the rest of the backup, with the server stopped:

```sh
docker compose stop server rustfs
docker run --rm --volumes-from "$(docker compose ps -aq rustfs)" -v "$PWD:/backup" \
  alpine tar czf /backup/museion-rustfs.tar.gz -C /data .
docker compose up -d
```

To restore it, along with the rest (on a new machine, the second command makes the volume):

```sh
docker compose stop server rustfs
docker compose create rustfs
docker run --rm --volumes-from "$(docker compose ps -aq rustfs)" -v "$PWD:/backup" alpine sh -c '
  tar tzf /backup/museion-rustfs.tar.gz > /dev/null &&
  find /data -mindepth 1 -delete &&
  tar xzf /backup/museion-rustfs.tar.gz -C /data'
docker compose up -d
```
