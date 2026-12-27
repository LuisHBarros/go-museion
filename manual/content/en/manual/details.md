# Fix book details and covers

Museion believes what your files say, and files are not always right. Here you correct a title, order a series, deal with a missing cover, and remove a book.

## Change the details

Open a book, then *••• More*, then *Edit the details*. Only an Owner sees it.

![The edit page of a book, with fields for title, authors, series, number and genres, and the cover beside them](../../../shots/edit.light.jpg "Everything about a book, on one page.")

Change what you need: **Title**, **Authors**, **Series** and **Number**, **Genres**, **Description**, **Publisher**, **First published**, **Language** and **ISBN**. Press *Save*. You land on the book, with the new details.

## Authors, genres and series

Type in the field. Matching names show below it; click one. If the name is new, click *Create “…”*. Pressing <kbd>Enter</kbd> takes the first match, or creates the name when nothing matches.

A new name is created at once, even if you then press *Cancel*. To remove a name from this book, click it, at the ×. A book has one series and one publisher, so a second pick replaces the first.

**Number** is the place in the series. It may be a decimal, such as 1.5 for the story between the first and the second.

## A book without a cover

Covers are made in the background, one at a time, so after a large import give them a few minutes. Museion takes the cover from inside the file: the cover image of an EPUB, the first pages of a comic, or a first PDF page that is one large picture. A PDF that starts with plain text gets no cover.

When making a cover fails, the server tries again by itself, later and later. In the end it gives up. After you fix the cause, such as a full disk or unreachable storage, open *Manage the library* and press *Try them again* under **Missing covers**. It says how many covers are queued.

A broken image fails again. There is no way to upload a cover of your own: fix the file, delete the book and add the new file.

## Delete a book

At the bottom of the edit page, press *Delete this book* and confirm.

This cannot be undone. The server's copy of the file and its covers are deleted. So are everyone's progress and bookmarks for it, and it leaves all favorites and collections. Want to keep the file? First use *Download*, under *••• More*.

If the book came from a [scanned folder](folders.md), the original stays there, and the next scan adds it again. Remove it from the folder too.

The exact rules are in [Library](../../../../docs/reference/library.md#catalog).
