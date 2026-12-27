# HTTPS y teléfonos

Para leer en un teléfono o una tableta, tu biblioteca necesita una dirección que empiece por https. Pones delante un proxy inverso y lo compruebas.

## Por qué

Cuando inicias sesión, el navegador la guarda en una cookie. Solo conserva esa cookie con HTTPS o en el propio equipo. Además, con HTTP sin cifrar, tu contraseña cruzaría la red a la vista de cualquiera que esté en ella. Por eso Museion se niega, a propósito.

Compose además solo deja conectarse al propio equipo. Las dos cosas se resuelven con un proxy inverso: un servidor pequeño que habla HTTPS con el mundo y pasa las peticiones a Museion.

## Lo que debe hacer el proxy

Usa el proxy inverso que quieras. Tiene que:

- tener un certificado en el que confíen los navegadores y responder por HTTPS;
- pasar las peticiones a `127.0.0.1:8000`;
- definir `X-Forwarded-For`, o añadirle la dirección del cliente;
- estar nombrado en `TRUSTED_PROXIES`.

Los libros son grandes, así que comprueba también que tu proxy acepte subidas grandes y espere las peticiones lentas.

Necesitas además un nombre, como `books.example.com`, que apunte a tu equipo.

## Un ejemplo

Con [Caddy](https://caddyserver.com) en el mismo equipo, este es un ejemplo de toda la configuración:

```
books.example.com {
    reverse_proxy 127.0.0.1:8000
}
```

Consigue el certificado solo. Con otro proxy, haz las mismas cuatro cosas a su manera.

## Nombra el proxy

Museion cuenta las contraseñas erróneas por dirección. Si no confía en el proxy, todos parecen venir de la misma, y los errores de una persona pueden bloquear a todas.

Pregunta a Docker qué dirección tiene el proxy, vista desde el contenedor:

```sh
docker inspect -f '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' $(docker compose ps -q server)
```

Imprime algo como `172.18.0.1`. Ponlo en `.env`, con `/32` al final, y ejecuta `docker compose up -d`:

```sh
TRUSTED_PROXIES=172.18.0.1/32
```

Esto es para un proxy en el mismo equipo, sin tocar `MUSEION_BIND`. Si abriste el puerto a otros equipos, podrían entrar por la misma puerta de enlace y hacerse pasar por cualquiera.

## Compruébalo en el teléfono

![La página de un libro en un teléfono, con su portada y el botón para seguir leyendo](../../../shots/book-phone.light.jpg "Un libro, en un teléfono.")

1. Apaga el Wi-Fi si la biblioteca debe funcionar fuera de casa. Abre `https://books.example.com/health/db`. Dice `OK`, sin avisos sobre el certificado.
2. Abre `https://books.example.com` e inicia sesión. Sigues dentro después de recargar.
3. Como Propietario, cambia un ajuste desde el teléfono y abre *historial*. La dirección que aparece al lado debe ser la de tu teléfono, no la del proxy.

## Qué se ve sin HTTPS

Desde otro dispositivo, con el puerto cerrado como viene, el navegador no llega a la biblioteca. Si abriste el puerto y usas `http://`, la portada se ve, pero al iniciar sesión responde: *logging in from a browser needs HTTPS: over plain HTTP it does not keep the session cookie*.

Más en [Despliegue](../../../../docs/reference/deployment.md#tls) y [Proxies inversos](../../../../docs/reference/configuration.md#reverse-proxies).
