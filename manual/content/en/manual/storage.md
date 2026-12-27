# Books on S3

Books live on the machine's disk, and that is fine. Here you learn when S3 is worth it, and how to move your books there and back.

## Is it worth it

S3 is a way to store files in a *bucket* on a storage service. It helps when the disk of your machine is too small, or when the service keeps your files safer than that disk does. It costs money or another program to look after, one more password, and a second thing to back up. If your books fit on the disk, stay there.

The service can be AWS or anything that speaks S3. RustFS is one example that you can run yourself. The database stays where it is, and the server still needs some free disk for uploads.

## Give the server the keys

Create a bucket and a key that may read and write it. Put the key in `.env`:

```sh
AWS_ACCESS_KEY_ID=your-key-id
AWS_SECRET_ACCESS_KEY=your-secret
```

Run `docker compose up -d`. The keys stay in the environment: they never go into the database or the app.

## Point at the bucket

Open *Manage the library*, then *settings*, and find **Storage**.

![The storage part of the settings page, with fields for the bucket, region, endpoint and prefix, and buttons to move books](../../../shots/storage.light.jpg "Where new books go.")

Fill in **S3 bucket**. For AWS, fill in **S3 region**. For another service, fill in **S3 endpoint**, its web address as seen from the container, where `localhost` is the container itself. Many such services also need *Use path-style URLs*. **S3 prefix** is an optional folder inside the bucket.

Set **Store new books in** to *S3* and press *Save storage*. The server writes a small test file and removes it. You see *Saved* and *Currently using s3*. If it fails, you see why, and nothing changes.

## Move the books

New books now go to the bucket. Old ones stay on the disk and still open. To move them, press *Move to s3* under **Moving books** and confirm. Reload the page to see the count. Each file is copied and checked before the original is deleted.

The way back is the same: choose *Local storage*, *Save storage*, then *Move to local*. Check first that the disk has room.

A book that fails stays where it was. Start the move again to retry. While books are on S3, the bucket, endpoint and prefix cannot change.

## Unused files

A crash or a broken move can leave files that no book uses. *Check for unused files* counts them. Reload, and if there are any, *Delete unused files* removes them.

It trusts the database. Never delete after [restoring an old backup](backup.md) before you understand what would go, and never let two libraries share a bucket and prefix.

Details are in [Storage](../../../../docs/reference/storage.md#s3).
