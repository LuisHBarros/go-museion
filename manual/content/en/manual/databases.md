# PostgreSQL or MySQL

Museion keeps its catalog in SQLite, a single file that needs no care. It can use PostgreSQL or MySQL instead. Choose before you add books.

## Stay with SQLite

For a home or a small group, SQLite is the right answer. It is already there, it has no password and no second server, and a backup is one archive.

Choose another database if you already run your library that way, or if you have a real reason, not a feeling that bigger is better.

## Use PostgreSQL

Download `compose.postgres.yaml` from the [latest release](https://github.com/LuisHBarros/go-museion/releases/latest), into the folder with `compose.yaml`. Choose a password and put it in `.env`:

```sh
DB_PASSWORD=choose-a-long-one
```

Start with both files:

```sh
docker compose -f compose.yaml -f compose.postgres.yaml up -d
```

Docker starts the database, prepares it, then starts Museion. `docker compose -f compose.yaml -f compose.postgres.yaml ps` shows `db` and `server` as healthy.

For MySQL, do the same with `compose.mysql.yaml`.

From now on, pass both files to **every** command. Forget the second one with `up`, and the server starts on SQLite, with a library that looks empty. Nothing is lost: run it again with both files. If you also have a `compose.override.yaml`, add it with another `-f`.

## Nothing moves by itself

There is no tool that copies a library from one database to another. A new database starts empty: no books, no accounts, no progress. You would create the owner again and add the files again, and everyone would lose their place.

Old files stay in the data volume, used by nobody. Do not force a cleanup while you might still go back.

So decide on the first day. More about the settings is in [Deployment](../../../../docs/reference/deployment.md#compose), and backups differ too: see [Back up and restore](backup.md).
