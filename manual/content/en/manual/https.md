# HTTPS and phones

To read on a phone or a tablet, your library needs an address that starts with https. You put a reverse proxy in front and check it.

## Why

After you sign in, the browser keeps your session in a cookie. It keeps that cookie only over HTTPS, or on the machine itself. Over plain HTTP your password would also cross the network for anyone on it to read. So Museion refuses, on purpose.

Compose also lets only the machine itself connect. Both things are solved by a reverse proxy: a small server that speaks HTTPS to the world and passes requests to Museion.

## What the proxy must do

Use any reverse proxy you like. It must:

- have a certificate that browsers trust, and answer on HTTPS;
- pass the requests to `127.0.0.1:8000`;
- set `X-Forwarded-For`, or add the client's address to it;
- be named in `TRUSTED_PROXIES`.

Books are large, so also check that your proxy accepts big uploads and waits for slow requests.

You need a name too, such as `books.example.com`, that points to your machine.

## One example

With [Caddy](https://caddyserver.com) on the same machine, this is one example of the whole configuration:

```
books.example.com {
    reverse_proxy 127.0.0.1:8000
}
```

It gets the certificate by itself. With another proxy, do the same four things its way.

## Name the proxy

Museion counts wrong passwords per address. Unless it trusts the proxy, everyone seems to come from one address, and one person's mistakes can lock out all.

Ask Docker which address the proxy has, as seen from the container:

```sh
docker inspect -f '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' $(docker compose ps -q server)
```

It prints something like `172.18.0.1`. Put it in `.env`, with `/32` after it, and run `docker compose up -d`:

```sh
TRUSTED_PROXIES=172.18.0.1/32
```

This is for a proxy on the same machine, with `MUSEION_BIND` left alone. If you opened the port to other machines, they could come through the same gateway and pretend to be anyone.

## Check it from the phone

![The page of a book on a phone, with its cover and the button to continue reading](../../../shots/book-phone.light.jpg "A book, on a phone.")

1. Turn off Wi-Fi if the library should work away from home. Open `https://books.example.com/health/db`. It says `OK`, with no certificate warning.
2. Open `https://books.example.com` and sign in. You stay signed in after a reload.
3. As an Owner, change a setting on the phone and open *history*. The address beside it should be your phone's, not the proxy's.

## What it looks like without HTTPS

From another device, with the port closed as it comes, the browser cannot reach the library at all. If you opened the port and use `http://`, the front page shows, but signing in answers: *logging in from a browser needs HTTPS: over plain HTTP it does not keep the session cookie*.

More in [Deployment](../../../../docs/reference/deployment.md#tls) and [Reverse proxies](../../../../docs/reference/configuration.md#reverse-proxies).
