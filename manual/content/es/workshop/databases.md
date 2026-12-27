# Tres bases de datos, un SQL

SQLite, PostgreSQL y MySQL ejecutan las mismas consultas. Aquí están las pocas reglas que lo hacen posible, y la que SQLite no puede enseñarte.

## Escribe ? y pasa por el Dialect

`db.Dialect`, en `internal/platform/db/dialect.go`, es el nombre de la base de datos en uso. Escribe cada consulta como una constante con marcadores `?` y ejecútala a través del dialecto:

```go
err := r.d.QueryRow(ctx, r.db,
	`SELECT COUNT(*) FROM bookmarks WHERE user_id = ? AND book_id = ?`,
	userID, bookID).Scan(&n)
```

En PostgreSQL, `Rebind` convierte los signos en `$1` y `$2`. Usa `InsertID` para obtener un id nuevo y `Upsert` para insertar o actualizar, porque cada una de las tres lo hace a su manera. Una regla de lint, `constantSQL`, rechaza las consultas armadas por partes.

## Transacciones

`db.WithTransaction` hace commit cuando tu función devuelve nil, y rollback ante un error o un panic. Tu función recibe un `tx`. Úsalo para todas las consultas de dentro.

Usar el pool en su lugar es un error, y donde peor sale es en SQLite. El pool tiene una sola conexión, la transacción la ocupa y tu consulta se queda esperándola.

## Primero bloquear

Un límite como «1000 marcadores en un libro» es un recuento seguido de una inserción. Dos peticiones pueden contar 999 a la vez. La respuesta está en `reading/bookmark_repository.go`:

```go
func (r *Repository) CountBookmarksForUpdate(ctx context.Context, userID, bookID int64) (int64, error) {
	if err := r.d.LockRow(ctx, r.db, `SELECT id FROM users WHERE id = ?`, userID); err != nil {
		return 0, err
	}
	return r.CountBookmarks(ctx, userID, bookID)
}
```

`LockRow` añade `FOR UPDATE`, así que una segunda petición del mismo usuario espera hasta que la primera haga commit. Debe ser la **primera** sentencia de la transacción. MySQL fija lo que ve una transacción en su primer `SELECT` simple, así que un bloqueo tomado más tarde protege un recuento viejo.

## Comprobar al escribir

La otra manera es poner la condición en la sentencia que escribe. El generador de portadas guarda su trabajo solo si nada cambió desde que lo leyó:

```go
"UPDATE cover_jobs SET attempts = ?, next_attempt_at = ?, last_error = ? WHERE attempts = ? AND " + ofBook
```

`ofBook` comprueba además el `uid` del libro, porque SQLite puede dar el id de un libro borrado al siguiente.

## Horas

Usa `db.Now()`, nunca `time.Now().UTC()`. Recorta la hora a microsegundos, que es lo que conservan las tres. Si no, la hora que devuelves después de guardar no coincide con la que lees más tarde.

## Migraciones

Un cambio de esquema es un archivo up y un archivo down con el mismo número, tres veces:

```text
migrations/sqlite/0020_thing.up.sql
migrations/sqlite/0020_thing.down.sql
migrations/postgres/...
migrations/mysql/...
```

Usa el siguiente número libre. Los archivos van incluidos en el binario. El servidor nunca migra por su cuenta, así que ejecuta `make migrate-up` o se negará a arrancar.

## Por qué SQLite esconde las condiciones de carrera

SQLite recibe una sola conexión, así que sus transacciones nunca se solapan. Allí `LockRow` no hace nada. Un código sin ningún bloqueo pasa todas las pruebas en SQLite y falla en las otras dos.

Por eso la prueba de un límite usa `dbtest.Race`, que lanza muchas peticiones a la vez, y tienes que ejecutarla también contra un servidor. `TestBookmarkLimitRace`, en `reading`, es un buen ejemplo para copiar. [Pruebas](tests.md) explica cómo.
