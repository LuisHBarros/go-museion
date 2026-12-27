# Pruebas

Dónde están las pruebas, cómo ejecutarlas en las tres bases de datos y qué no dejará pasar CI.

## Ejecuta lo que necesites

```sh
go test ./internal/modules/reading -run TestBookmarkLimitRace -race
go test . -run TestEveryRouteIsGuarded
make cover-check
```

El primer comando ejecuta una prueba de un módulo. El segundo, una prueba de la aplicación completa. El tercero lo ejecuta todo con el detector de carreras y termina con una línea `total coverage:`.

## Dónde viven

- Las **pruebas de módulo** están junto al código, en `internal/modules/X`. Construyen un solo módulo, con un sustituto del inicio de sesión.
- Las **pruebas de la aplicación** son los archivos `*_test.go` de la raíz. `newTestServer`, en `main_test.go`, llama al `newApp` de verdad, así que las guardas y las conexiones son las que se publican.
- Las **pruebas en el navegador** están en `web/e2e`. Las pruebas unitarias de la aplicación web, en `web/src`.

Dos utilidades hacen buena parte del trabajo.

`dbtest.Open`, en `internal/platform/db/dbtest`, da a cada prueba una base de datos vacía y migrada, y la elimina después. Úsala en toda prueba nueva que necesite una.

`apitest.Serve`, en `internal/platform/apitest`, envía una petición a un handler y compara la petición y la respuesta con `api/openapi.yaml`. Un estado o un campo que el archivo no describe hace fallar la prueba.

## En PostgreSQL o MySQL

Las pruebas usan SQLite salvo que `TEST_DB_DRIVER` diga otra cosa. Arranca un servidor desechable con Docker e indícalo en las variables. Los comandos están en [PostgreSQL y MySQL](../../../../docs/reference/development.md#postgresql-and-mysql). Cada prueba crea allí una base de datos y la elimina, así que nunca las apuntes a un servidor que guarde algo que quieras conservar.

Mira la salida. Una prueba omitida no demuestra nada.

## Pruebas cuyo nombre termina en Dialect

Algunas cosas no existen en SQLite, como el bloqueo que hace que dos migraciones se esperen entre sí. Esas pruebas llaman a `dbtest.NotSQLite`, y sus nombres terminan en `Dialect`. Con las variables del servidor definidas, esto las ejecuta y falla si alguna se omitió o si no se ejecutó ninguna:

```sh
scripts/check-dialect-tests.sh
```

En sentido contrario está `dbtest.SQLiteOnly`, para lo que trata de SQLite en sí.

Las pruebas de S3 funcionan igual: se omiten sin `TEST_S3_ENDPOINT`. Consulta [S3](../../../../docs/reference/development.md#s3).

## Cobertura

`make cover-check` exige al menos un 65% de todas las sentencias **y** al menos un 50% de cada función. El segundo límite es el que te vas a encontrar. Una función nueva con un camino de error sin probar puede hacer fallar el build aunque el total esté bien. La salida nombra la función.

## Pruebas en el navegador

```sh
make web build
cd web
npx playwright install --with-deps
npx playwright test
```

Arrancan el binario compilado con una base de datos SQLite temporal detrás de un proxy HTTPS, y se ejecutan en Chromium, Firefox y WebKit. Compila antes: prueban `bin/museion`, no tu código fuente.

## Pruebas de carga

```sh
make loadtest
```

Llevan la etiqueta de build `loadtest`, así que las ejecuciones normales no las ven. Una envía 20 subidas a la vez y comprueba el pico de memoria del servidor. En CI se ejecutan de noche, y cuando el workflow se lanza a mano.

Siguiente: [cambiar una ruta](routes.md), donde hablan casi todas estas pruebas.
