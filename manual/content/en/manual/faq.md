# Questions

The things people ask in the first week, answered without ceremony.

## Which files can it open?

EPUB, PDF, CBZ and CBR. Not MOBI or AZW3: an upload says *unsupported format*, and a folder scan passes over them. Convert them first with a tool such as Calibre.

## What about books with copy protection?

Museion does not remove or work around DRM. A protected file from a store may land in the library, and then will not open properly. Use files without protection.

## Can others see what I read?

Not in the app. Progress, bookmarks, favorites and collections are yours, and Owners do not see them. Whoever runs the machine can open the database, as with any server. More in [People](people.md#what-stays-private).

## Does it phone home?

No. There is no telemetry and no update check, and the web app loads nothing from other sites. The server talks to the S3 service and the database that you configure. If you open the settings with no S3 keys set, the S3 library may look for a role from your cloud provider.

## Is there a phone app?

No. Open your library in the phone's browser. It needs [HTTPS](https.md).

## Does it work with OPDS or a Kobo?

No. There is no OPDS catalog and no Kobo sync. To read on an e-reader, open the book, then *••• More*, *Download*, and copy the file over.

## How big can a library be?

There is no tested number to promise. Your disk or bucket is the first limit, and you can set your own with `LIBRARY_MAX_GB`.

## Which languages does it speak?

The app speaks English, Português and Español. It follows your browser, and you can change it in the menu under your name. This manual is in the same three languages.

## I come from Calibre. What happens?

Point a [folder scan](folders.md) at your Calibre library. Museion adds the EPUB, PDF, CBZ and CBR files, and leaves the folder as it was.

It reads what is inside each file, including the series that Calibre writes into an EPUB. It does not read Calibre's database, `metadata.opf` or `cover.jpg`. Changes that live only there do not come along. A book kept in two formats arrives twice.

## Can my family each have an account?

Yes, and they should. Each gets their own page in each book. See [People](people.md).
