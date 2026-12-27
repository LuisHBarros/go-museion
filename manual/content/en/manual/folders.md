# Folders and scans

Already have a shelf of files on the machine? Museion can read that folder and add what it finds, without touching a single file in it.

## Show Museion the folder

The server runs in a container, so it sees only what you hand to it. In the folder with `compose.yaml`, create `compose.override.yaml`, with your own path on the left:

```yaml
services:
  server:
    volumes: ["/path/to/books:/library:ro"]
```

`:ro` means read only. Then add this line to `.env`, in the same folder:

```sh
LIBRARY_PATHS=/library
```

`LIBRARY_PATHS` takes the path inside the container, the right side. For several folders, mount each one and list them with commas.

Apply the change:

```sh
docker compose up -d
```

Docker recreates the server. The files must be readable by any user of the machine, because Museion does not run as root.

## Scan now

In the app, open your name, then *Manage the library*. Under **Folders on the server**, press *Look now*. You see *Looking…*, and at the end a count: added, already here, failed.

Keep the tab open until the count appears. A first scan of a large folder takes a while, and closing the tab stops it.

A scan goes through the folders inside your folder too. It takes EPUB, PDF, CBZ and CBR files, and passes over everything else, hidden files, and links inside the folder.

Added books are copied into the library. You need disk space for that second copy.

## Scan by itself

Open *settings* and fill in **Minutes between folder scans**: at least 15, or 0 to turn scheduled scans off. Press *Save settings*. From then on, new files appear without you.

Leave the field empty to follow `SCAN_INTERVAL` from `.env`, such as `SCAN_INTERVAL=6h`. Without either, nothing is scanned until you ask.

## What a scan does not do

It does not mirror the folder. A file that you change there arrives as a new book, beside the old one. A file that you remove there stays in the library.

And a book that you delete in the app, while its file is still in the folder, comes back with the next scan. To get rid of it, remove the file from the folder first.

The rest of the rules are in [Ingest](../../../../docs/reference/ingest.md#folder-scans).
