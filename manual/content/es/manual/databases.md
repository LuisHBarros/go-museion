# PostgreSQL o MySQL

Museion guarda su catálogo en SQLite, un solo archivo que no pide cuidados. Puede usar PostgreSQL o MySQL en su lugar. Elige antes de añadir libros.

## Quedarse con SQLite

Para una casa o un grupo pequeño, SQLite es la respuesta correcta. Ya está ahí, no tiene contraseña ni un segundo servidor, y la copia de seguridad es un solo paquete.

Elige otra base de datos si ya llevas así tu biblioteca, o si tienes una razón de verdad, no la sensación de que más grande es mejor.

## Usa PostgreSQL

Descarga `compose.postgres.yaml` de la [última versión](https://github.com/LuisHBarros/go-museion/releases/latest) en la carpeta donde está `compose.yaml`. Elige una contraseña y ponla en `.env`:

```sh
DB_PASSWORD=choose-a-long-one
```

Arranca con los dos archivos:

```sh
docker compose -f compose.yaml -f compose.postgres.yaml up -d
```

Docker arranca la base de datos, la prepara y luego arranca Museion. `docker compose -f compose.yaml -f compose.postgres.yaml ps` muestra `db` y `server` como healthy.

Para MySQL, haz lo mismo con `compose.mysql.yaml`.

De ahora en adelante, pasa los dos archivos a **todos** los comandos. Si olvidas el segundo con `up`, el servidor arranca con SQLite, con una biblioteca que parece vacía. No se pierde nada: ejecútalo otra vez con los dos archivos. Si además tienes un `compose.override.yaml`, añádelo con otro `-f`.

## Nada se mueve solo

No hay ninguna herramienta que copie una biblioteca de una base de datos a otra. Una base de datos nueva empieza vacía: sin libros, sin cuentas, sin progreso. Tendrías que crear de nuevo al propietario y añadir otra vez los archivos, y todos perderían su lugar.

Los archivos antiguos se quedan en el volumen de datos, sin que nadie los use. No fuerces una limpieza mientras aún puedas querer volver atrás.

Así que decide el primer día. Hay más sobre los ajustes en [Despliegue](../../../../docs/reference/deployment.md#compose), y las copias de seguridad también cambian: consulta [Copia de seguridad](backup.md).
