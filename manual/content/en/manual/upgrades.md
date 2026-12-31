# Upgrade

A new version is out. Back up, install it, look that all is well. If it is not, you can go back.

Read the notes of the [release](https://github.com/LuisHBarros/go-museion/releases) first, and of those you skipped. Only the latest release gets fixes.

## Back up

Always, and first. See [Back up and restore](backup.md).

## With the installer

Did `museion install` set up your library? Then its program also upgrades it. On the server's machine, download the one of the new release and run it:

```sh
url=https://github.com/LuisHBarros/go-museion/releases/latest/download
curl -fLO $url/museion-linux-amd64 -fLO $url/SHA256SUMS &&   # or museion-linux-arm64
  sha256sum -c --ignore-missing SHA256SUMS &&
  chmod +x museion-linux-amd64 &&
  ./museion-linux-amd64 update
```

It asks for the folder, and changes nothing until you confirm. Then it copies the database to `update-backups` in that folder, and starts the new version. It does not copy the books, nor a database on a server of your own.

If it stops halfway, run it again. [Upgrades](../../../../docs/reference/deployment.md#with-museion-update) has the details.

## Pull and start

This is for a library that you set up by hand. In the folder with `compose.yaml`:

```sh
docker compose pull && docker compose up -d
```

With PostgreSQL or MySQL, both commands need both compose files. Docker downloads the new version, updates the database, and then starts the server.

## Check

```sh
docker compose ps
curl localhost:8000/health/db
```

The server shows as running and, after half a minute, healthy. The second command says `OK`. Then open a book. If something fails, `docker compose logs migrate server` says why.

## Pin a version

Without a choice you get `latest`. That is good for trying, and surprising for a library you care about. Put the exact version you want in `.env`, taken from the release:

```sh
MUSEION_VERSION=1.4.2
```

A full version never moves. To upgrade, change the number, then pull and start. The installer pins the version for you, and `museion update` changes it. A short one, such as `1.4`, follows its patch releases. Before 1.0, a new minor version may break programs that use the API.

## Go back

After `museion update`, put back the copy that it made: [these steps](../../../../docs/reference/deployment.md#go-back-with-the-backup-of-an-update) have every command.

After an upgrade by hand, the safest way is to [restore](../../../../docs/reference/backup.md#restore) the backup from before it, with the old `MUSEION_VERSION`. Either way, you lose what happened since.

The other way rolls back the database changes of the new version, and deletes what they added. It must happen **before** you change `MUSEION_VERSION`, because only the new version knows how. Follow [Upgrades](../../../../docs/reference/deployment.md#upgrades) exactly.

With MySQL, an update that stops halfway cannot be undone: restore the backup.
