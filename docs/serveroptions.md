# Server options: implementation plan

Plan for runtime server options in **go-museion**, written to be handed to Claude Code.
It follows the repository as of commit `aa4c29c` (S3 storage and the `settings` module merged).

---

## 1. Goal

Let the Sudo user change a few server-wide options from the admin UI, without editing `.env`
or restarting: whether people can sign up, the server's display name, upload and scan limits,
session length and login lockout. The first-run screen also needs a public endpoint telling it
whether setup is done.

## 2. Design decisions

### 2.1 One typed row, not a key/value table

The repo already stores settings as a **single-row typed table**: `storage_settings` has
`id = 1`, real columns, `CHECK` constraints and defaults. Server options follow the same pattern
in a new `server_options` table, instead of a generic `key`/`value` table, because:

- each option gets its real type, a default and a `CHECK` constraint in all three databases;
- the Go struct maps one-to-one to the row, with no string parsing or unknown keys;
- adding an option is one migration with one `ALTER TABLE ... ADD COLUMN ... DEFAULT`.

A key/value table only pays off with dozens of options or plugin-defined ones. Neither applies.

### 2.2 Keep `storage_settings` separate

Storage settings have their own rules (no change during a move, S3 checks) and the mover job.
Do not merge them into `server_options`. Both live in the existing `settings` module.

### 2.3 What stays in the environment

Anything needed before the database opens, anything secret, and anything that touches the
host filesystem stays in env and is **not** editable from the UI:

| Stays in env | Why |
| --- | --- |
| `PORT`, `DB_*`, `CORS_ORIGINS` | Needed before the database opens |
| `S3_*` credentials | Secrets |
| `DATA_DIR`, `LIBRARY_PATHS` | Host paths. A Sudo account in the UI must not be able to point the scanner at `/etc` |

### 2.4 Env values become defaults

`UPLOAD_MAX_MB` and `SCAN_INTERVAL` are already read from env. Their columns are **nullable**:
`NULL` means "use the env value (or the built-in default)". Once the Sudo user saves a value in
the UI, the database wins. Existing installs keep working with no data migration.

### 2.5 Options dropped from the first proposal

- `setup_completed`: redundant. Setup is done when a user exists; compute it with the existing
  `HasUsers` query so it can never disagree with the users table.
- `allowed_formats`, `cover_width`: no real need yet, and changing the cover width would make
  existing covers inconsistent. Leave them out.
- Feature flags (`opds_enabled`, `community_enabled`, `public_notes_enabled`): add each one in the
  same PR as its feature, never before.
- Per-user preferences (theme, reading direction): a separate user settings table, later.

## 3. Options

| Column | Type | Default | Range | Used by |
| --- | --- | --- | --- | --- |
| `server_name` | text | `'Museion'` | 1 to 60 characters | UI title, future OPDS feed |
| `registration_mode` | text | `'closed'` | `open` or `closed` | auth: `POST /auth/register` |
| `upload_max_mb` | integer, nullable | `NULL` (env) | 1 to the env ceiling (see 6.2) | ingest upload |
| `scan_interval_minutes` | integer, nullable | `NULL` (env) | 0 (off) or 15 to 10,080 | ingest scanner |
| `session_ttl_hours` | integer | `3` | 1 to 720 | auth: new sessions only |
| `login_max_attempts` | integer | `5` | 3 to 50 | login lockout |
| `login_lockout_minutes` | integer | `15` | 1 to 1,440 | login lockout |
| `updated_at` | datetime | now | | audit |

`registration_mode` never blocks the **first** account: while no user exists, registration is
always allowed, so a fresh install can be set up. An `invite` mode can be added later with an
invites table; it is out of scope here.

## 4. Map

```mermaid
flowchart TD
    subgraph HTTP
        PUB[GET /setup<br/>public]
        ADM[GET, PUT /settings/server<br/>Sudo]
    end
    subgraph settings
        SVC[ServerOptions service<br/>validate, save, cache]
        CACHE[atomic.Pointer cache]
        REPO[repository<br/>server_options row id 1]
    end
    API[settings/api.Options<br/>Current]
    subgraph consumers
        AUTH[auth<br/>register, session TTL, lockout]
        ING[ingest<br/>upload cap, scan interval]
    end
    ENV[env defaults<br/>UPLOAD_MAX_MB, SCAN_INTERVAL]
    DB[(db)]

    PUB --> SVC
    ADM --> SVC
    SVC --> REPO --> DB
    SVC --> CACHE
    ENV --> SVC
    AUTH --> API
    ING --> API
    API -.implemented by.-> SVC
```

## 5. Package layout

```
internal/modules/settings/api/
  api.go              ServerOptions struct + Options interface (what other modules use)

internal/modules/settings/
  server.go           ServerOptions validation, defaults, effective values
  server_repository.go
  server_service.go   load at startup, Update, Current (cached)
  server_handler.go   GET /setup, GET and PUT /settings/server
  *_test.go

internal/modules/auth/
  lockout.go          in-memory login attempt limiter
  lockout_test.go

migrations/{sqlite,postgres,mysql}/0005_server_options.{up,down}.sql
```

## 6. Contracts

### 6.1 `settings/api`

```go
type ServerOptions struct {
    ServerName          string
    RegistrationOpen    bool
    UploadMaxBytes      int64         // effective: DB value, else env, else default
    ScanInterval        time.Duration // effective; 0 = scheduled scans off
    SessionTTL          time.Duration
    LoginMaxAttempts    int
    LoginLockout        time.Duration
}

type Options interface {
    // Current returns the effective options. It never touches the database:
    // it reads a cached copy that Update replaces.
    Current() ServerOptions
}
```

`auth` and `ingest` import only `settings/api`, which keeps `check-modules.sh` green.

### 6.2 Effective values and the env ceiling

- `upload_max_mb`: effective = DB value if set, else `UPLOAD_MAX_MB`, else 1024. The env
  value is also a **ceiling**: the UI cannot raise uploads above what the operator allowed in
  env. `PUT` with a larger value returns `400` naming the ceiling.
- `scan_interval_minutes`: effective = DB value if set, else `SCAN_INTERVAL`, else 0.

### 6.3 Caching

The service loads the row once at startup and keeps it in an `atomic.Pointer[ServerOptions]`.
`Update` writes the row and then swaps the pointer. There is one process, so no
cross-instance invalidation is needed. `Current()` is lock-free and cheap enough to call on
every request.

## 7. Schema (`0005_server_options`, all three dialects)

```sql
CREATE TABLE server_options (
    id                    INTEGER  PRIMARY KEY,
    server_name           TEXT     NOT NULL DEFAULT 'Museion',
    registration_mode     TEXT     NOT NULL DEFAULT 'closed',
    upload_max_mb         INTEGER,
    scan_interval_minutes INTEGER,
    session_ttl_hours     INTEGER  NOT NULL DEFAULT 3,
    login_max_attempts    INTEGER  NOT NULL DEFAULT 5,
    login_lockout_minutes INTEGER  NOT NULL DEFAULT 15,
    updated_at            DATETIME NOT NULL,
    CONSTRAINT server_options_single_row CHECK (id = 1),
    CONSTRAINT server_options_registration_mode_check CHECK (registration_mode IN ('open', 'closed')),
    CONSTRAINT server_options_session_ttl_check CHECK (session_ttl_hours BETWEEN 1 AND 720),
    CONSTRAINT server_options_login_attempts_check CHECK (login_max_attempts BETWEEN 3 AND 50),
    CONSTRAINT server_options_lockout_check CHECK (login_lockout_minutes BETWEEN 1 AND 1440)
);

INSERT INTO server_options (id, updated_at) VALUES (1, CURRENT_TIMESTAMP);
```

Write the Postgres and MySQL versions in the style of `0004_storage` (types, `VARCHAR` sizes,
`TIMESTAMPTZ`). Validation also lives in Go, so `400` errors name the field; the `CHECK`s are the
safety net.

**Existing installs:** the migration creates the row with `registration_mode = 'closed'`.
A server that already has users therefore closes sign-ups on upgrade. Call this out in the
release notes; it is the safe default for a public VPS.

## 8. Endpoints

| Method and path | Who | Body | Result |
| --- | --- | --- | --- |
| `GET /setup` | Anyone | | `200 {"needs_setup": bool, "setup_token_required": bool, "server_name": "...", "registration_open": bool}`. `setup_token_required` and `registration_open` are true while `needs_setup` is true. `Cache-Control: no-store`. |
| `GET /settings/server` | Sudo | | `200` all options, with both the saved value and the effective value for `upload_max_mb` and `scan_interval_minutes`, plus `upload_max_mb_ceiling` |
| `PUT /settings/server` | Sudo | all fields; `null` for the two nullable ones means "use env" | `200` the new options; `400` with the field on invalid input |

`PUT` replaces every field, like `PUT /settings/storage`, so the client always sends the whole form.

## 9. Consumers

### 9.1 auth

- **Register:** inside the existing serializable transaction, after `HasUsers`:
  if users exist and `Current().RegistrationOpen` is false, return `ErrRegistrationClosed`
  -> `403 {"error":"registration is closed"}`.
- **Session TTL:** replace the `tokenLifetime` constant with `Current().SessionTTL` when
  creating a session. Existing sessions keep their expiry.
- **Login lockout** (`lockout.go`): an in-memory map keyed by lowercased username **and** by
  client IP, counting failed logins in a sliding window of `LoginLockout`. At
  `LoginMaxAttempts` failures, login answers `429` with `Retry-After` until the window passes,
  even with the right password. A success clears the username's counter. Entries older than the
  window are pruned by the existing session cleanup ticker. Cap the map at 100,000 entries
  (drop the oldest) so it cannot grow without bound. The client IP is `r.RemoteAddr`; do not
  trust `X-Forwarded-For` until a trusted proxy setting exists.

### 9.2 ingest

- **Upload cap:** read `Current().UploadMaxBytes` per request instead of the value given at
  construction.
- **Scanner:** the loop wakes every minute, reads `Current().ScanInterval`, and starts a scan
  when that much time has passed since the last one. A changed interval takes effect within a
  minute, with no restart and no channels.

## 10. Wiring (`main.go`)

```go
serverOptions, err := settings.NewServerOptions(ctx, conn, dialect, settings.EnvDefaults{
    UploadMaxMB:  cfg.UploadMaxMB,
    ScanInterval: cfg.ScanInterval,
})
// pass serverOptions (as settings/api.Options) to auth.NewService and ingest.NewService
settings.NewServerHandler(serverOptions, authService /* for HasUsers via a small interface */, logger).
    Routes(mux, requireSudo)
```

`GET /setup` needs "does any user exist". Pass it in as a small interface
(`interface{ HasUsers(ctx) (bool, error) }`) satisfied by the auth service, so settings does
not import auth. If that crosses the module rule, expose `HasUsers` through a new `auth/api`
interface instead.

## 11. Build order (one PR each)

1. **Migration + settings/api + service + handler:** table in three dialects, cache, effective
   values, `GET /setup`, `GET` and `PUT /settings/server`, tests.
2. **auth uses the options:** registration closed after setup, session TTL, tests for both.
3. **Login lockout:** limiter, `429` with `Retry-After`, pruning, tests with a fake clock.
4. **ingest uses the options:** per-request upload cap with the env ceiling, scanner reading the
   interval each minute, tests.

## 12. Tests that must exist

- Fresh database: `GET /setup` says `needs_setup: true, registration_open: true`; the first
  registration, with the setup token, succeeds as Sudo; after it, `needs_setup: false` and a second registration gets
  `403` while mode is `closed`, and succeeds after Sudo sets `open`.
- `PUT /settings/server` by a regular user -> `403`; with an invalid value -> `400` naming the field;
  the change is visible through `Current()` immediately and survives a restart.
- `upload_max_mb` above the env ceiling -> `400`; `null` falls back to env.
- A session created after changing `session_ttl_hours` to 24 expires in 24 hours; older
  sessions keep their expiry.
- Five wrong passwords -> the sixth attempt gets `429` even with the right password; after the
  window it works; a correct login resets the counter.
- Changing `scan_interval_minutes` makes the scanner run on the new schedule without a restart
  (fake clock).

## 13. Definition of done

- `make lint` and `make test` pass on all three dialects; `check-modules.sh` passes.
- No new dependencies.
- README documents the options, which ones stay in env, and the registration change on upgrade.

## 14. Out of scope

Invite links, feature flags for unbuilt features, per-user preferences, a trusted-proxy
setting for `X-Forwarded-For`, and editing `LIBRARY_PATHS` from the UI.
