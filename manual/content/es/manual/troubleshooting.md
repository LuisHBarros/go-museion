# Cuando algo falla

Busca tu síntoma. Si no está aquí, pregunta a los registros: `docker compose logs migrate server`.

## No puedes entrar desde el teléfono

**Causa.** La dirección no es HTTPS. Con el puerto cerrado, como viene, el teléfono no llega a la biblioteca. Con él abierto por `http://`, al iniciar sesión responde que necesita HTTPS. Un certificado en el que el teléfono no confía también falla.

**Solución.** Sigue [HTTPS y teléfonos](https.md).

## Demasiados intentos fallidos

**Causa.** Cinco contraseñas erróneas para un mismo nombre en 15 minutos, salvo que hayas cambiado esas cifras. Ahora hasta la correcta tiene que esperar. Si todos quedan bloqueados a la vez, probablemente tu proxy inverso no está en `TRUSTED_PROXIES`.

**Solución.** Espera, o ejecuta `docker compose restart server`, que olvida los recuentos. Luego [nombra el proxy](https.md#name-the-proxy).

## Subida rechazada: ocupado

**Causa.** Ya hay dos subidas en curso, quizá desde otra pestaña u otra persona. El servidor responde con el estado 503.

**Solución.** Espera y pulsa *Reintentar*. Para permitir más, sube `UPLOAD_MAX_CONCURRENT` en `.env` y ejecuta `docker compose up -d`.

## Falta espacio o la biblioteca está llena

**Causa.** Ambos son el estado 507. Museion mantiene libres 1024 MB del disco, y un libro necesita el doble de su tamaño mientras se añade. *The library is full* significa que se llegó a `LIBRARY_MAX_GB`.

**Solución.** Libera espacio, sube el límite o [mueve los libros a S3](storage.md). Los cambios en `.env` necesitan `docker compose up -d`.

## Un libro no tiene portada

**Causa.** El archivo no tiene ninguna, su imagen está dañada o el servidor se rindió tras varios fallos. O simplemente aún no está hecha.

**Solución.** Consulta [Un libro sin portada](details.md#a-book-without-a-cover).

## La búsqueda no encuentra nada

**Causa y solución**, según lo que diga el recuento:

- *0 añadidos, 0 ya en la biblioteca, 0 con errores*: `LIBRARY_PATHS` está vacío, o la carpeta no tiene archivos EPUB, PDF, CBZ ni CBR. Los archivos ocultos y los enlaces se pasan por alto.
- Archivos *con errores*: la ruta está mal o no está montada, o el servidor no puede leerla. El registro la nombra.
- *ya en la biblioteca*: los libros ya están. Todo bien.

Revisa [la preparación de la carpeta](folders.md#show-museion-the-folder), con la línea `:ro` y la misma ruta en ambos lados.

## El servidor no arranca tras actualizar

**Causa.** `docker compose logs migrate server` lo dice. *Migrations behind* significa que la base de datos no se actualizó. *A migration which this version does not know* significa que volviste a una versión anterior. *Did not finish* significa que una actualización de MySQL se rompió a medias.

**Solución.** En el primer caso, `docker compose up -d` ejecuta la actualización. En el segundo, regresa a la versión más nueva y [vuelve atrás como se debe](upgrades.md#go-back). En el tercero, [restaura la copia](backup.md#restore).

## S3 no se está usando

**Causa.** La página de configuración dice *En uso local* y muestra por qué: faltan las claves, un bucket no responde, o la región o el endpoint están mal.

**Solución.** Corrige la causa, ejecuta `docker compose up -d` si cambiaste `.env` y pulsa *Guardar almacenamiento* con *S3* elegido. Los libros añadidos mientras tanto están en el disco; [muévelos](storage.md#move-the-books).

## Olvidaste la única contraseña de propietario

No hay comando ni correo para restablecerla. Lo que puedes hacer, de mejor a peor:

1. **Existe otro Propietario.** Pulsa *Restablecer contraseña* en *personas*.
2. **Aún tienes la sesión iniciada en alguna parte.** Añade un segundo Propietario en *personas*, inicia sesión con él y restablece la tuya.
3. **Ninguna de las dos.** Tienes que editar la base de datos a mano. No es una función con soporte.

Para la tercera necesitas una cuenta cuya contraseña conozcas. Con SQLite, primero [haz una copia](backup.md) y luego convierte esa cuenta en Propietario, con su nombre de usuario en lugar de `reader`:

```sh
docker compose stop server
docker run --rm --volumes-from "$(docker compose ps -aq server)" alpine sh -c \
  "apk add --no-cache sqlite && sqlite3 /data/museion.db \"UPDATE users SET role='sudo' WHERE username='reader'\""
docker compose start server
```

Inicia sesión con esa cuenta y restablece la contraseña olvidada en *personas*.

¿No hay ninguna otra cuenta? En el mismo lugar, ejecuta primero `UPDATE server_options SET registration_mode='open'`, arranca el servidor, regístrate, luego detenlo y asciende la cuenta nueva. Cierra el registro después.

Con PostgreSQL o MySQL, las mismas sentencias pasan por `psql` o `mysql` en el contenedor `db`.
