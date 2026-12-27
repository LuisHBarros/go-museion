# Glossary

This page explains the words that a newcomer meets in the app and in these docs. Each says what the word means in Museion.

## Active backend

The storage backend where new book files and covers go. The `sudo` user picks it: local disk or S3. See [Storage](storage.md).

## API

The JSON interface of Museion over HTTP. The web app and other clients use it, and it is described in `api/openapi.yaml`. See [Routes](routes.md).

## Audit log

The record of what `sudo` changed: accounts, settings, file moves and cleanups. Only `sudo` can read it, and entries are kept for 180 days. See [Auth: audit log](auth.md#audit-log).

## Backend

A place that holds book files and covers. Museion has two: the local disk and S3. See [Storage](storage.md).

## Bearer token

The random text that a login returns. A client sends it in the `Authorization` header to show who it is. See [Auth: sessions and cookies](auth.md#sessions-and-cookies).

## Bookmark

A place that a user marked in a book, with an optional note and quote. It is private to that user. See [Library: bookmarks](library.md#bookmarks).

## CBZ and CBR

Comic book files: images packed in a ZIP (CBZ) or RAR (CBR) archive. Museion reads them page by page. See [Ingest](ingest.md).

## CFI

EPUB Canonical Fragment Identifier: text that points to one place inside an EPUB. Museion stores it in the locator and does not parse it. See [Library: reading progress](library.md#reading-progress).

## CIDR

A way to write a range of IP addresses, such as `127.0.0.1/32`. `TRUSTED_PROXIES` takes a list of them. See [Configuration: reverse proxies](configuration.md#reverse-proxies).

## Cleanup

The job that deletes files under `books/` and `covers/` that no book uses. `sudo` starts it, or it runs on a schedule. See [Storage: cleanup](storage.md#cleanup).

## Collection

A personal, ordered list of books. Only its owner can see it. See [Library: collections](library.md#collections).

## Container

A packaged, isolated way to run a program, such as with Docker. Museion can run in one, and has Compose files for it. See [Deployment: compose](deployment.md#compose).

## Cover job

A note in the database that a book still needs its cover. A background worker does these jobs, also after a restart. See [Ingest: covers](ingest.md#covers).

## Dialect

The kind of database in use: SQLite, PostgreSQL or MySQL. The same code runs on all three. See [Architecture: database](architecture.md#database).

## Duplicate

A file that the library already has, with the same SHA-256. It is not added again. See [Ingest](ingest.md).

## EPUB

A common e-book format. It is one of the four formats Museion accepts, with PDF, CBZ and CBR. See [Ingest](ingest.md).

## Favorite

A mark that a user puts on a book. It is private and is not a collection. See [Library: collections](library.md#collections).

## Folder scan

Adding the books found in the folders of `LIBRARY_PATHS`. The folders are only read. See [Ingest: folder scans](ingest.md#folder-scans).

## Ingest

Turning a file into a book: checking it, reading its metadata, storing it and creating the catalog entry. See [Ingest](ingest.md).

## Library

The catalog of the server: books and their authors, genres, publishers and series. All users see the same one. See [Library](library.md).

## Locator

The exact place in a book, saved with reading progress and bookmarks. It is a CFI for EPUB and a page number for PDF and comics. See [Library: reading progress](library.md#reading-progress).

## Lockout

A pause on logins after too many failures for a username or an IP address. Login answers `429` until it ends. See [Auth: lockout](auth.md#lockout).

## Manual entry

A book that `sudo` created through the API instead of adding a file through ingest. The server does not delete its file. See [Library: catalog](library.md#catalog).

## Metadata

What is known about a book, such as title, authors and series. Ingest reads it from the file, and may guess some of it from the file name. See [Ingest](ingest.md).

## Migration

A change to the database tables that comes with a new version. The server never runs migrations by itself and does not start if one is missing. See [Deployment: upgrades](deployment.md#upgrades).

## Module

A part of the server code with one job, such as `auth` or `library`. Modules talk to each other only through small `api` packages. See [Architecture: module boundaries](architecture.md#module-boundaries).

## Reading progress

Where a user is in a book, and whether it is finished. It is private to that user. See [Library: reading progress](library.md#reading-progress).

## Reverse proxy

A server in front of Museion that receives the requests and passes them on, often to add TLS. Museion must be told which proxies to trust. See [Configuration: reverse proxies](configuration.md#reverse-proxies).

## S3

An object storage service from AWS, and the same protocol in other services such as MinIO. Museion can keep book files and covers there. See [Storage: s3](storage.md#s3).

## Series index

The number of a book inside its series. It can have a fraction, such as 1.5. See [Library: catalog](library.md#catalog).

## Server options

Settings that `sudo` changes while the server runs, such as the session length. They are kept in the database. See [Server options](settings.md).

## Session

One login of a user. It ends at logout or when it expires. See [Auth: sessions and cookies](auth.md#sessions-and-cookies).

## Setup token

The secret needed to create the first account on a new server. It comes from `SETUP_TOKEN` or from the server log. See [Auth: first account](auth.md#first-account).

## Signed link

A link to a book file, cover or comic page that works without a token for a limited time. It is made for one user. See [Auth: signed links](auth.md#signed-links).

## Slug

A simple form of a name or title, in lowercase with hyphens. Museion uses it to tell that two names are the same. See [Library: catalog](library.md#catalog).

## Storage key

The path of a file inside a backend, such as `comics/one.cbz`. Each book records the key of its file and of its cover. See [Library: catalog](library.md#catalog).

## Sudo

The administrator role. A `sudo` user manages the library, the accounts and the settings. See [Auth: roles](auth.md#roles).

## TLS

The encryption behind HTTPS. Museion itself serves plain HTTP, so a reverse proxy usually adds TLS. See [Deployment: tls](deployment.md#tls).

## Upload

Sending book files to the server through the API or the web app. Only `sudo` can do it. See [Ingest: uploads](ingest.md#uploads).
