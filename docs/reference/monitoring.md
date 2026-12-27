# Monitoring

This page describes the logs, health checks, metrics and alerts of the server. Read it
if you run a server.

## Logs

Logs go to stderr, one line per request with its method, route, status, bytes,
`duration_ms` and `request_id`. The query string is never logged, as it has the
signature of signed links; the path only shows with an error. Every line about a
request has its id, which the answer has too, as `X-Request-ID`. A proxy may choose the
id: at most 64 letters, digits or dashes. Health checks only show with `LOG_LEVEL=debug`.

`LOG_FORMAT` and `LOG_LEVEL` choose the format and the level: see
[Configuration](configuration.md).

## Health checks

`GET /health` answers `200` when the server runs. `GET /health/db` answers `200` when
the database also answers within 2 seconds, and `503` otherwise. Neither needs a login.
`server healthcheck` asks `/health/db` on this machine, and the image uses it as its
Docker health check.

## Metrics

`METRICS_ADDR=:9090` serves `GET /metrics` on a port of its own. It has no
authentication, so compose does not publish it: run Prometheus in the same Docker
network.

| Metric | Type | Labels |
| --- | --- | --- |
| `museion_http_requests_total` | counter | `route`, `method`, `code` |
| `museion_http_request_duration_seconds` | histogram | `route`, `method` |
| `museion_imports_total` | counter | `source` (`upload`, `scan`), `result` (`added`, `duplicate`, `too_large`, `unsupported`, `no_room`, `failed`) |
| `museion_storage_errors_total` | counter | `backend` (`local`, `s3`), `operation` (`put`, `open`, `read`, `delete`, `exists`, `list`) |
| `museion_login_failures_total` | counter | `reason` (`invalid_credentials`, `locked_out`, `error`) |
| `museion_last_scan_timestamp_seconds` | gauge | none; absent until a scan completes |
| `museion_cover_jobs` | gauge | `state` (`due`, `waiting`, `gave_up`) |
| `museion_cover_oldest_due_seconds` | gauge | none; 0 if no job is due |
| `museion_disk_free_bytes`, `museion_disk_size_bytes` | gauge | none; the disk of `DATA_DIR`, on Linux only |
| `museion_library_bytes` | gauge | none; all book files, on every backend |
| `museion_build_info` | gauge | `version`, `commit` |

The metrics of the Go runtime and of the process are there too.

A request that matches no route has `route="none"`, and an unusual method has
`method="other"`.

A cover job is `waiting` until its next attempt, and also while it runs. During its last
attempt it is `gave_up` already. `POST /library/covers/retry` (`sudo`) tries those
again, and the log says why each one failed.

## Alerts

[`deploy/prometheus/alerts.yml`](../../deploy/prometheus/alerts.yml) expects a
job named `museion`:

```yaml
rule_files: [alerts.yml]
scrape_configs:
  - job_name: museion
    static_configs: [{targets: ["server:9090"]}]
```

| Alert | Severity | Fires when |
| --- | --- | --- |
| `MuseionDown` | critical | The server does not answer for 2 minutes |
| `MuseionErrors` | warning | Over 5% of the answers are `5xx`, without `507`, for 10 minutes |
| `MuseionDiskAlmostFull` | warning | Under 10% of the disk of `DATA_DIR` is free for 15 minutes |
| `MuseionStorageFailing` | warning | A storage backend keeps failing for 10 minutes |
| `MuseionCoversStuck` | warning | A cover job has been due for over an hour and the server starts none |

A long queue after a large import does not fire `MuseionCoversStuck`. Covers that the
server gave up on, and a full library, do not alert: see `gave_up` and `no_room` above.

`make alerts` checks the rules and runs their tests.
