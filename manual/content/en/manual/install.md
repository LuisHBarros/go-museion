# Install with Docker

Three commands, and your library is running. You need [Docker with Compose](https://docs.docker.com/compose/install/), and an empty folder.

On Linux, the installer can do all of this for you, account included: see [Compose](../../../../docs/reference/deployment.md#compose). To do it by hand:

## Start the server

Download `compose.yaml` from the [latest release](https://github.com/LuisHBarros/go-museion/releases/latest) into the folder. Then, in that folder:

```sh
docker compose up -d
```

Docker downloads Museion, creates its database and starts it. The first time takes a minute.

## Check that it is up

```sh
curl localhost:8000/health/db
```

It answers `OK`. If it does not, `docker compose logs` says why.

## Get your setup token

The first person to register owns the library, so Museion wants proof that this is you. It prints a token that only someone with access to the machine can see:

```sh
docker compose logs server | grep setup_token
```

Copy what comes after `setup_token=`. Restarted the server before you used it? Then ask again: each start prints a new one.

## Open it

Go to `http://localhost:8000` **on the same machine**. You see the front page, and a button that says *Set up this library*.

> **On another device?** It will not let you sign in yet. A browser only keeps your session over HTTPS, or on the machine itself. That is on purpose, and the chapter on HTTPS shows how to give your library an address of its own.
