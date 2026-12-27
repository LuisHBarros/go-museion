# Is it well?

Most days you learn that the library works because someone is reading. When you want to know before they tell you, look here.

## Ask it

```sh
curl localhost:8000/health/db
```

`OK` means that the server runs and its database answers. `/health` checks the server alone. Neither needs a sign-in, so an uptime checker can call `https://books.example.com/health/db`.

`docker compose ps` shows the same verdict: `healthy` or `unhealthy`. An unhealthy container is not restarted for that alone, so somebody has to look.

## Read the logs

```sh
docker compose logs --since 1h server
```

There is one line per request, with its result. Look for `level=ERROR` and `level=WARN`. To follow along while you try something, use `docker compose logs -f server`.

## Metrics and alerts

If you already run Prometheus, set this in `.env` and run `docker compose up -d`:

```sh
METRICS_ADDR=:9090
```

Prometheus must join the same Docker network and read `server:9090`. The metrics have no password, so never publish that port.

The project ships ready alerts: the server is down, many errors, the disk is nearly full, storage keeps failing, covers are stuck. A full library and covers that were given up do not alert.

No Prometheus? For a home, an uptime check on the address above is enough. Add a look at the free disk space now and then: a full disk is the trouble you can see coming.

Whatever you choose, a check that nobody reads protects nothing. Pick one that reaches you.

The names of the metrics and the alert file are in [Monitoring](../../../../docs/reference/monitoring.md#metrics).
