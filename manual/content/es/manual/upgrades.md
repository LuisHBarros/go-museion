# Actualizar

Salió una versión nueva. Haz una copia, descárgala y revisa que todo esté bien. Si no lo está, puedes volver atrás.

Lee primero las notas de la [versión](https://github.com/LuisHBarros/go-museion/releases), y las de las que te saltaste. Solo la última versión recibe correcciones.

## Haz una copia

Siempre, y antes que nada. Consulta [Copia de seguridad](backup.md).

## Descarga y arranca

En la carpeta donde está `compose.yaml`:

```sh
docker compose pull && docker compose up -d
```

Con PostgreSQL o MySQL, los dos comandos necesitan los dos archivos compose. Docker descarga la versión nueva, actualiza la base de datos y luego arranca el servidor.

## Comprueba

```sh
docker compose ps
curl localhost:8000/health/db
```

El servidor aparece como en ejecución y, tras medio minuto, como healthy. El segundo comando dice `OK`. Luego abre un libro. Si algo falla, `docker compose logs migrate server` dice por qué.

## Fija una versión

Si no eliges, recibes `latest`. Está bien para probar, y da sorpresas en una biblioteca que te importa. Pon en `.env` la versión exacta que quieres, tomada de la publicación:

```sh
MUSEION_VERSION=1.4.2
```

Una versión completa nunca se mueve. Para actualizar, cambia el número, descarga y arranca. Una corta, como `1.4`, sigue sus versiones de parche. Antes de la 1.0, una versión menor nueva puede romper programas que usan la API.

## Vuelve atrás

Lo más seguro es [restaurar](../../../../docs/reference/backup.md#restore) la copia de antes de actualizar, con el `MUSEION_VERSION` anterior. Pierdes lo que pasó desde entonces.

La otra vía revierte los cambios que la versión nueva hizo en la base de datos y elimina lo que añadieron. Debe hacerse **antes** de cambiar `MUSEION_VERSION`, porque solo la versión nueva sabe cómo. Sigue [Actualizaciones](../../../../docs/reference/deployment.md#upgrades) al pie de la letra.

Con MySQL, una actualización que se detiene a medias no se puede deshacer: restaura la copia.
