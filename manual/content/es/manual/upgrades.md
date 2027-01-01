# Actualizar

Salió una versión nueva. Haz una copia, instala la versión y revisa que todo esté bien. Si no lo está, puedes volver atrás.

Lee primero las notas de la [versión](https://github.com/LuisHBarros/go-museion/releases), y las de las que te saltaste. Solo la última versión recibe correcciones.

## Haz una copia

Siempre, y antes que nada. Consulta [Copia de seguridad](backup.md).

## Con el instalador

¿Montaste tu biblioteca con `museion install`? Entonces su programa también la actualiza. En la máquina del servidor, descarga el de la versión nueva y ejecútalo. En arm64, cambia el valor de `bin` por `museion-linux-arm64`:

```sh
url=https://github.com/LuisHBarros/go-museion/releases/latest/download
bin=museion-linux-amd64
curl -fLO $url/$bin -fLO $url/SHA256SUMS &&
  sha256sum -c --ignore-missing SHA256SUMS &&
  chmod +x $bin &&
  ./$bin update
```

Pregunta cuál es la carpeta y no cambia nada hasta que confirmas. Después copia la base de datos a `update-backups`, en esa carpeta, y arranca la versión nueva. No copia los libros, ni una base de datos que esté en un servidor tuyo.

Si se detiene a medias, ejecútalo otra vez. Los detalles están en [Actualizaciones](../../../../docs/reference/deployment.md#with-museion-update).

## Descarga y arranca

Esto es para una biblioteca que montaste a mano. En la carpeta donde está `compose.yaml`:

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

Una versión completa nunca se mueve. Para actualizar, cambia el número, descarga y arranca. El instalador fija la versión por ti, y `museion update` la cambia. Una corta, como `1.4`, sigue sus versiones de parche. Antes de la 1.0, una versión menor nueva puede romper programas que usan la API.

## Vuelve atrás

Después de `museion update`, vuelve a poner la copia que hizo: [estos pasos](../../../../docs/reference/deployment.md#go-back-with-the-backup-of-an-update) tienen todos los comandos.

Después de actualizar a mano, lo más seguro es [restaurar](../../../../docs/reference/backup.md#restore) la copia de antes, con el `MUSEION_VERSION` anterior. De las dos formas, pierdes lo que pasó desde entonces.

La otra vía revierte los cambios que la versión nueva hizo en la base de datos y elimina lo que añadieron. Debe hacerse **antes** de cambiar `MUSEION_VERSION`, porque solo la versión nueva sabe cómo. Sigue [Actualizaciones](../../../../docs/reference/deployment.md#upgrades) al pie de la letra.

Con MySQL, una actualización que se detiene a medias no se puede deshacer: restaura la copia.
