# Errores y límites

Una sola forma para los errores, una tabla corta de qué hacer con cada código y cómo ponerle nombre a una petición para que el propietario la encuentre en el registro.

## La forma

Un error tiene un código de estado y, casi siempre, este cuerpo:

```json 404 Not Found
{
  "error": "book not found"
}
```

Actúa según el código de estado. El texto es para personas y puede cambiar.

La excepción es una dirección o un método que no existe. Responde `404` o `405` en texto plano. No esperes JSON en todos los errores: un proxy intermedio tiene los suyos.

## Los códigos

| Código | Significa | Tu cliente debe |
|---|---|---|
| `400` | la petición está mal | corregirla, no reintentar |
| `401` | no hay token, o está muerto | iniciar sesión otra vez |
| `403` | no puedes, o falta `X-Museion-Client` | no reintentar |
| `404` | no existe, o es de otra persona | quitarlo de tu lista |
| `409` | choca: nombre ocupado, todavía en uso, ya en marcha | avisar al usuario |
| `413` | demasiado grande | enviar menos |
| `415` | archivo no compatible | saltar el archivo |
| `422` | llegaste a un límite | avisar al usuario |
| `429` | demasiado rápido, o demasiados inicios de sesión fallidos | esperar lo que diga `Retry-After` |
| `500` | el servidor falló | probar más tarde e informarlo |
| `503` | ocupado, o deteniéndose | esperar, respetar `Retry-After` si viene |
| `507` | disco o biblioteca llenos | dejar de subir |

Una trampa: `POST /auth/password` responde `401` cuando la **contraseña actual** es incorrecta. Tu sesión está bien, así que no cierres la sesión del usuario.

## Cuerpos estrictos

Un cuerpo JSON tiene como máximo 1 MiB. Un campo que la ruta no conoce se rechaza, así que una errata no puede pasar en silencio:

```sh Un campo mal escrito
curl -X PUT localhost:8000/library/books/1 \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"titel": "x"}'
```

```json 400 Bad Request
{
  "error": "invalid JSON body"
}
```

Y ten en cuenta que un `PUT` sobre un libro, autor, género, editorial o serie lo reemplaza: un campo que omitas queda vacío.

## Esperar

Reintenta un `429` y un `503` después de los segundos que indica `Retry-After`, y ríndete tras unos pocos intentos. Reintenta los `GET` sin problema. Antes de repetir un `POST`, comprueba que el primero no haya funcionado. Una subida se puede repetir sin riesgo: la segunda vez responde `duplicate`.

El servidor tiene 10 segundos para responder la mayoría de las peticiones. Las subidas, los archivos de los libros y los escaneos tienen más.

## Ids de petición

Cada respuesta tiene una cabecera `X-Request-ID`, y el registro del servidor tiene el mismo valor. Inclúyelo en tus informes de errores.

Puedes elegirlo tú, con hasta 64 letras, dígitos y `-`:

```sh Poner nombre a una petición
curl -i localhost:8000/auth/me \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Request-ID: my-app-42"
```

```text 200 OK
X-Request-Id: my-app-42
```

La línea del registro termina entonces con `request_id=my-app-42`.

## Límites que conviene saber

| Qué | Límite |
|---|---|
| `limit` en una lista | 200 |
| guardados de progreso | 2 por segundo |
| colecciones por usuario | 500 |
| libros en una colección | 10 000 |
| marcadores por libro | 1000 |

La lista completa de rutas, con los errores de cada una, está en [Rutas](../../../../docs/reference/routes.md). Todos los campos están en `/openapi.yaml`, que tu propio servidor entrega a quien lo pida.
