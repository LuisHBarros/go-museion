# Cambiar una ruta

Una lista de pasos, vista sobre una ruta pequeña: `PUT /library/books/{id}/favorite`. Síguelos en orden y las pruebas encontrarán lo que olvidaste.

## 1. Handler

En `collections/favorites_handler.go`. Lee la entrada, llama al servicio y responde:

```go
func (h *Handler) addFavorite(w http.ResponseWriter, r *http.Request, userID int64) {
	if bookID, ok := httpjson.PathID(w, r, "id"); ok {
		h.done(w, r, h.svc.AddFavorite(r.Context(), userID, bookID))
	}
}
```

`done` responde `204`, o deja que `fail` convierta el error en un estado. Un error nuevo necesita su caso allí, o el cliente recibe un `500`.

Para un cuerpo JSON, usa `httpjson.Decode`. Haz que cada campo obligatorio sea un puntero y responde `400` cuando sea nil, para que `{}` no pueda borrar nada.

## 2. Servicio

En `collections/favorites.go`. Las reglas y el SQL viven por debajo del handler. Añadir dos veces el mismo favorito funciona, y un libro inexistente da `ErrBookNotFound`.

## 3. Registrar y proteger

Añade el patrón al mapa de `Routes`:

```go
"PUT /library/books/{id}/favorite":        h.addFavorite,
```

El módulo envuelve todo con la guarda que recibe, y `newApp` le pasa `authHandler.RequireLibrary`. Una ruta que solo puede llamar el propietario necesita `requireSudo`.

## 4. La especificación

`api/openapi.yaml` se escribe a mano:

```yaml
/library/books/{id}/favorite:
  put:
    operationId: addFavorite
    responses:
      "204": {description: "It is one now, also if it already was."}
      "404": {$ref: "#/components/responses/NotFound"}
```

Enumera todos los estados que la ruta puede responder. `TestSpecificationHasEveryRoute` falla si falta una ruta, y `TestEveryRouteIsGuarded` lee de este archivo quién puede llamarla. En una ruta del propietario, `403` debe apuntar a `Forbidden`, o el rol no se comprueba.

Los tipos de la aplicación web salen de este archivo. Vuelve a generarlos y haz commit del resultado, o `make web-check` falla:

```sh
cd web
npm ci --prefix tools
npm run types
```

## 5. Las dos tablas de pruebas

En `openapi_test.go`, añade una línea a `TestEveryAnswerIsAsDescribed`:

```go
{"PUT /library/books/1/favorite", 204},
```

Si la ruta recibe JSON, añade también un cuerpo con **todos** los campos a `fullBodies` en `required_test.go`. `TestRequiredFieldsAreRequired` quita entonces un campo cada vez y compara con la lista `required` de la especificación.

## 6. Documentos y Bruno

- Añade la ruta a su tabla en [Rutas](../../../../docs/reference/routes.md).
- Añade una petición en `bruno/`; aquí, `bruno/favorites/Add favorite.bru`.

`make manual-check` falla si la tabla y la especificación no coinciden. Nada comprueba la petición de Bruno: la prueba eres tú.

## 7. Registro de auditoría

Un cambio que solo puede hacer el propietario se anota en el registro de auditoría, salvo que la ruta esté bajo `/library/`. Llama a `Audit` de `auth/api` dentro de la transacción del cambio, como hace `settings`:

```go
return authapi.Audit(ctx, tx, s.dialect, actionSetOptions, strings.Join(changed, ", "))
```

Nunca pongas un secreto en el detalle. `TestEveryAnswerIsAsDescribed` cuenta las entradas, así que una que falte hace fallar la prueba. Un favorito pertenece a un solo usuario, así que no tiene entrada.

## Comprobarlo

```sh
go test . ./internal/modules/collections -race
make lint
```

Ambos deben pasar antes de [enviar el cambio](contributing.md).
