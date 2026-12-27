# Back up and restore

Your books, your accounts and everyone's page sit on one machine, and disks die. Here is what to copy, how often, and how to know it works.

## What to copy

- The **data volume**: book files, covers and, with SQLite, the database.
- With PostgreSQL or MySQL, a **dump** of the database, taken the same day.
- With [S3](storage.md), the **bucket**, or turn on its versioning.
- `.env` and your compose files.

## The shape of it

Stop the server, copy, start it again. A SQLite file copied while in use can be broken, so do not skip the stop. Your library is away for as long as the copy takes.

The exact commands are in [Backup](../../../../docs/reference/backup.md#backup). Run them in the folder with `compose.yaml`. You end up with `museion-data.tar.gz`, and with another database also `museion.sql`.

Then move the copy **off the machine**. A backup on the same disk is a second copy of the same bad day.

## A habit to keep

Back up before every [upgrade](upgrades.md), and on a fixed day: weekly if books arrive often, monthly if not. Keep a few old ones. A mistake is often noticed late.

## Restore

A restore replaces the whole library with the one from the backup. Take the database and the files from the same day, then follow [Restore](../../../../docs/reference/backup.md#restore). Do not go on past a failed command.

Right after the start, open *settings* and set **Hours between cleanups** to 0, if it was not. The old database does not know newer files, and a cleanup deletes what it does not know.

## Rehearse once

A backup that was never restored is a hope. On another machine, or a spare laptop, follow the restore with a real copy. Then, on that machine:

1. Sign in with your usual password.
2. See your books and covers.
3. Open one book, and check that it is at the right page.

If your books are on S3, do not give the rehearsal your S3 keys. It would use the same bucket as the real library, and a delete there would delete your books. Those books will not open in the rehearsal; accounts and catalog still tell you the backup is sound.
