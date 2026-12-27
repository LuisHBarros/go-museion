# Progreso y marcadores

Guarda por dónde va un lector, para que otro dispositivo pueda seguir desde ahí, y señala lugares a los que volver. Cada usuario ve solo los suyos.

## Di dónde estás

Un guardado tiene un `locator`, el lugar exacto, y un `percent` de 0 a 1. El localizador depende del formato:

| Formato | Localizador | Cuenta desde |
|---|---|---|
| EPUB | `cfi:epubcfi(...)`, un CFI de EPUB | |
| PDF | `page:42` | 1 |
| CBZ, CBR | `page:17` | 0 |

```sh Guardar el progreso en el libro 1
curl -i -X PUT localhost:8000/library/books/1/progress \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
       "percent": 0.42}'
```

```text 204 No Content
(no body)
```

Léelo de vuelta:

```sh ¿Dónde iba?
curl localhost:8000/library/books/1/progress \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "book_id": 1,
  "locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
  "percent": 0.42,
  "finished": false,
  "updated_at": "2026-12-27T14:16:08.810579Z"
}
```

`404` significa que todavía no hay ninguno. Abre el libro por el principio. `DELETE` en la misma dirección lo marca como no leído.

El servidor no interpreta el CFI. Usa uno que tu propio renderizador de EPUB pueda abrir, y ten presente que otro cliente también tiene que poder abrirlo.

## Terminado

A partir de 0.99 el libro cuenta como terminado, porque nadie pasa las últimas páginas de notas. También puedes enviar `"finished": true`.

`percent` es obligatorio. Omitirlo es un error, no un salto al principio:

```json 400 Bad Request
{
  "error": "percent is required"
}
```

## Cada cuánto guardar

Guarda como mucho cada 5 segundos, y una vez al cerrar el libro. El servidor acepta dos guardados por segundo de cada usuario. Con más responde `429`:

```text 429 Too Many Requests
Retry-After: 1

{"error":"too many saves, try again later"}
```

Gana el último guardado, también entre dispositivos. No hay fusión. Así que no guardes una posición antes de haber leído la almacenada, o un dispositivo recién abierto devolverá al lector a la página uno.

## Seguir leyendo

`GET /me/reading` lista los libros empezados, el último leído primero, cada uno con un breve resumen y el enlace a su portada. `?status=finished` lista los terminados.

## Marcadores

Un marcador es un lugar con una `note` y una `quote` opcionales.

```sh Marcar un lugar
curl localhost:8000/library/books/1/bookmarks \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
       "percent": 0.42,
       "quote": "It is a truth universally acknowledged",
       "note": "The first ball"}'
```

```json 201 Created
{
  "id": 1,
  "book_id": 1,
  "locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
  "percent": 0.42,
  "quote": "It is a truth universally acknowledged",
  "note": "The first ball",
  ...
}
```

`GET` en la misma dirección los lista, ordenados por `percent`.

Para cambiar uno, haz `PUT` a `/library/books/1/bookmarks/1`. `note` es obligatoria, y una `quote` que omitas se conserva. El lugar no se puede cambiar: borra el marcador y crea otro.

```sh Cambiar la nota
curl -X PUT localhost:8000/library/books/1/bookmarks/1 \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"note": "Read this again"}'
```

El límite es de 1000 marcadores por usuario en un libro. Si lo superas, recibes `422`. Consulta [marcadores](../../../../docs/reference/library.md#bookmarks).
