# Server options

This page lists the options that change the server while it runs. It is for the person who
runs a server, or anyone with the `sudo` role.

Sudo can change these options at runtime, without a restart, with
`GET` and `PUT /settings/server` (see [Routes](routes.md#settings)). The settings that
are read from the environment are in [Configuration](configuration.md), and the storage
settings in [Storage](storage.md).

## Options

| Field                    | Default   | Range                                 |
|--------------------------|-----------|---------------------------------------|
| `server_name`            | `Museion` | 1–60 characters, no control characters |
| `registration_mode`      | `closed`  | `open` or `closed`                    |
| `upload_max_mb`          | `null`    | `null` (use `UPLOAD_MAX_MB`) or 1 to `UPLOAD_MAX_MB` |
| `scan_interval_minutes`  | `null`    | `null` (use `SCAN_INTERVAL`), `0` (off) or 15–10080 |
| `session_ttl_hours`      | `3`       | 1–720                                 |
| `login_max_attempts`     | `5`       | 3–50                                  |
| `login_lockout_minutes`  | `15`      | 1–1440                                |
| `cleanup_interval_hours` | `0`       | `0` (off) or 1–720; the first cleanup comes a whole interval after the server starts |
| `comic_memory_mb`        | `200`     | 50–4096: server RAM, in MiB, for comic pages being read or sent |

While no account exists, registration is open whatever `registration_mode` says, and it
needs the setup token (see [Auth](auth.md)).

## Changing the options

`PUT` replaces every field, so send the whole form; an omitted nullable field
counts as `null`, an omitted `cleanup_interval_hours` as `0` and an omitted
`comic_memory_mb` as `200`. `GET` and `PUT` also return `upload_max_mb_effective`,
`scan_interval_minutes_effective`, `upload_max_mb_ceiling` and `updated_at`.
Errors: `400` naming the invalid field. If `UPLOAD_MAX_MB` is later lowered
below a saved `upload_max_mb`, the lower value applies.

```sh
curl -X PUT localhost:8000/settings/server -H "Authorization: Bearer $TOKEN" \
  -d '{"server_name":"Home library","registration_mode":"open","upload_max_mb":null,
       "scan_interval_minutes":360,"session_ttl_hours":24,
       "login_max_attempts":5,"login_lockout_minutes":15,
       "cleanup_interval_hours":0,"comic_memory_mb":200}'
```

A change is written to the audit log, with the names of the options that changed.

> **Upgrading:** the `0005_server_options` migration creates the options with
> `registration_mode` set to `closed`, so a server that already has users stops
> accepting sign-ups until sudo opens them.

## Comic memory

A comic page stays in the server's memory until the client has received it, and
`comic_memory_mb` bounds what all pages take together. Reading a page needs 50 MiB
of it free, the largest a page can be; when none is free in 5 seconds, the answer
is `503` with `Retry-After`. At most 4 comics are read at once, whatever the value.

## Cleanup

`cleanup_interval_hours` schedules the removal of files that no book uses. See
[Storage](storage.md) before you turn it on, and turn it off right after you
[restore](backup.md#restore) an old backup.
