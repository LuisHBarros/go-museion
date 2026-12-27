# Library settings

A few settings change how your library behaves, without a restart. The defaults are sensible. Here is when to leave them.

Open your name, then *Manage the library*, then *settings*. Change what you need and press *Save settings*. You see *Saved*.

![The settings page, with the library name, registration, limits and times written as short sentences](../../../shots/server-settings.light.jpg "Settings that read like sentences.")

## The name

**The library is called** sets the name at the top of the app. Call it after your family, your flat or your cat.

## Who may register

**Registration is** *closed* or *open*. Leave it closed and [add people yourself](people.md). Open it for an evening if many want in, then close it.

## Large files

**Maximum upload size in MB** matters when a big comic is refused. You can go up to `UPLOAD_MAX_MB` from `.env`, which is 1024 unless you set it. For more, raise that first and run `docker compose up -d`. Empty means: use that value.

## Folder scans

**Minutes between folder scans** is for [scanned folders](folders.md). Once an hour or less often is plenty for most homes.

## Staying signed in

**Hours per session** is 3. A session in use renews itself, up to 30 days after sign-in, so this is mostly how long an idle device stays signed in. If your tablet asks for the password every weekend, raise it. A change counts from the next sign-in.

## Wrong passwords

**Wrong passwords allowed** (5) and **Minutes locked out** (15) slow down guessing. Raise the first a little for a household of hopeful typists. Do not raise it far on a library that the internet can reach.

## Comics on a small machine

**Memory for comics in MB** caps the memory that comic pages may take, 200 by default. Raise it if readers of comics see the server answer that it is busy. Lower it on a very small machine.

## Cleanup

**Hours between cleanups** is 0, which is off. A cleanup deletes files that no book uses. Read [about unused files](storage.md#unused-files) before you turn it on, and set it to 0 right after you [restore a backup](backup.md), or newer books may be deleted as unused.

All ranges are in [Server options](../../../../docs/reference/settings.md#options).
