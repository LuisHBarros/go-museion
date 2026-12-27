# Tokens y cookies

Cómo demuestra tu cliente quién es, cuánto dura eso y qué puede y qué no puede hacer una página web servida desde otra dirección.

## Elige uno

Un programa, un script o una aplicación móvil debe usar el **token** de [tu primera petición](index.md), enviado como `Authorization: Bearer $TOKEN`.

Una página web servida desde la misma dirección que el servidor debe pedir una **cookie**. Así sus scripts nunca ven el token y no pueden filtrarlo.

```sh Iniciar sesión para obtener una cookie
curl -i -c jar localhost:8000/auth/login \
  -H "X-Museion-Client: my-app" \
  -d '{"username": "reader",
       "password": "Sample-pass-1!",
       "cookie": true}'
```

```text 200 OK
Set-Cookie: __Host-museion=24SSB...; Path=/;
  Expires=Sun, 27 Dec 2026 17:16:10 GMT;
  HttpOnly; Secure; SameSite=Strict

{"expires_at":"2026-12-27T17:16:10.10658Z"}
```

Sobre HTTP sin cifrar, los navegadores solo conservan una cookie así en `localhost`. Por eso el servidor rechaza con `400` un inicio de sesión con cookie desde cualquier otra página `http://`. Mejor eso que un inicio de sesión que parece funcionar y luego no.

## Envía X-Museion-Client

Con una cookie, toda petición que no sea `GET` ni `HEAD` necesita la cabecera `X-Museion-Client`. Sirve cualquier valor. El propio inicio de sesión también la necesita.

```sh Cerrar sesión sin la cabecera
curl -X POST localhost:8000/auth/logout -b jar
```

```json 403 Forbidden
{
  "error": "a request with the session cookie needs the header X-Museion-Client"
}
```

La razón: otro sitio puede hacer que un navegador envíe tu cookie, pero no puede añadir esta cabecera. Con un token bearer no te hace falta. Si una petición lleva ambos, gana el token.

## Mantén viva la sesión

Una sesión dura 3 horas, salvo que el propietario haya elegido otra duración. Cuando la usas y queda menos de la mitad de ese tiempo, se renueva, hasta 30 días después del inicio de sesión.

Una cookie renovada se envía de nuevo. Un token sigue siendo el mismo, y nada en la respuesta te dice el nuevo final. No dejes de usar un token porque `expires_at` haya pasado. Úsalo hasta recibir un `401` y entonces vuelve a iniciar sesión.

## Terminar sesiones

- `POST /auth/logout` termina esta sesión.
- `DELETE /auth/sessions` termina todas las tuyas, esta incluida.
- `POST /auth/password` cambia tu contraseña y termina tus otras sesiones.

Cada una responde `204`.

## No adivines contraseñas

Tras 5 inicios de sesión fallidos para un nombre de usuario en 15 minutos, el siguiente responde `429`, incluso con la contraseña correcta. El propietario puede cambiar ambos números.

```sh El sexto intento
curl -i localhost:8000/auth/login \
  -d '{"username": "reader",
       "password": "Wrong-pass-1!"}'
```

```text 429 Too Many Requests
Retry-After: 900

{"error":"too many failed logins, try again later"}
```

Espera los segundos que indica `Retry-After`. También hay un límite por dirección del cliente, diez veces más alto.

## Una página web en otra dirección

Un navegador bloquea una página así salvo que el propietario incluya su origen en [`CORS_ORIGINS`](../../../../docs/reference/configuration.md). En ese caso:

- Usa un token. La cookie no viaja entre sitios.
- Puedes enviar `Authorization` y `Content-Type`, y ninguna otra cabecera propia.
- Tu script no puede leer `Retry-After` ni `X-Request-ID`. Espera un tiempo fijo después de un `429` o un `503`.

Los programas fuera de un navegador pueden ignorar todo esto. Hay más en [sesiones y cookies](../../../../docs/reference/auth.md#sessions-and-cookies).
