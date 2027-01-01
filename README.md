# Museion

A quiet place for all the books you own. Museion keeps your e-books and comics on a
machine of yours, and opens them in the browser of any other.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="manual/shots/home.dark.jpg">
  <img src="manual/shots/home.light.jpg" alt="The home page, with the book being read in the middle and other covers beside it">
</picture>

- **Reads EPUB, PDF, CBZ and CBR** in the browser, with nothing to install.
- **Remembers your page** in every book, on every device.
- **Fills in the details**: it finds the title, the author, the series and the cover in
  the file.
- **Keeps your shelves**: collections, favorites, bookmarks and a search over everything.
- **Has room for others**: each person has an account, with their own pages and shelves.
- **Stays small**: one program, on an old laptop, a NAS or the smallest server you can rent.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="manual/shots/reader-epub.dark.jpg">
  <img src="manual/shots/reader-epub.light.jpg" alt="A novel open in the reader, two pages side by side">
</picture>

## Quick start

You need Linux and [Docker with Compose](https://docs.docker.com/compose/install/). The
installer is the server binary itself. On arm64, write `museion-linux-arm64` in every line that
has `museion-linux-amd64`:

```sh
url=https://github.com/LuisHBarros/go-museion/releases/latest/download
curl -fLO $url/museion-linux-amd64 -fLO $url/SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
chmod +x museion-linux-amd64
./museion-linux-amd64 install
```

While the image is private, run `docker login ghcr.io` first, with a token that has the
`read:packages` scope. The installer asks where the books and the database go, writes the
compose files, starts the server and creates your account. See
[Compose](docs/reference/deployment.md#compose) for what it asks and writes.

To upgrade later, download the program of the new release in the same way and run
`./museion-linux-amd64 update`. On arm64, use `museion-linux-arm64` in every one of those
lines. See [Upgrades](docs/reference/deployment.md#upgrades).

To do it by hand instead, download `compose.yaml` from the
[latest release](https://github.com/LuisHBarros/go-museion/releases/latest) into an empty
folder. Then start the server, and find the setup token for the first account in its log:

```sh
docker compose up -d
docker compose logs server | grep setup_token
```

Then open `http://localhost:8000` on the same machine, choose *Set up this library* and paste
the token. That first account owns the library: it adds the books and the other people.

To read on other devices, the library needs HTTPS: see [TLS](docs/reference/deployment.md#tls).

## Learn more

| You want to | Read |
|---|---|
| Use Museion, or run a library | the manual, in [English](manual/content/en/manual/index.md), [Português](manual/content/pt/manual/index.md) or [Español](manual/content/es/manual/index.md) |
| Write a program that talks to it | [the API part of the manual](manual/content/en/api/index.md) and [`api/openapi.yaml`](api/openapi.yaml) |
| Change Museion itself | [the workshop part of the manual](manual/content/en/workshop/index.md) |
| Look something up | [the reference](docs/reference/README.md) |
| Know what a word means | [the glossary](docs/reference/glossary.md) |

The reference has one page per subject:
[deployment](docs/reference/deployment.md),
[configuration](docs/reference/configuration.md),
[server options](docs/reference/settings.md),
[backup and restore](docs/reference/backup.md),
[monitoring](docs/reference/monitoring.md),
[accounts](docs/reference/auth.md),
[library](docs/reference/library.md),
[ingest](docs/reference/ingest.md),
[storage](docs/reference/storage.md),
[routes](docs/reference/routes.md),
[architecture](docs/reference/architecture.md) and
[development](docs/reference/development.md).

To see the manual as a site, with Node 26:

```sh
make manual manual-serve   # http://localhost:8080
```

## License

[MIT](LICENSE).
