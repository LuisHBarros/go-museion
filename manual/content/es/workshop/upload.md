# La vida de una subida

Sigue un EPUB desde la petición HTTP hasta convertirse en un libro con portada. Cada paso nombra su función, para que puedas leer el código a la par.

## La petición

`POST /library/books/upload` se registra en `ingest/upload.go`, detrás de `requireSudo`. `Handler.upload` hace tres cosas antes de leer un archivo.

1. Toma una plaza de `Uploads`, un `limit.Limiter`. Sin plaza no hay subida: `503`.
2. Limita el cuerpo completo con `http.MaxBytesReader`.
3. Lee el formulario multipart parte por parte, así un archivo grande nunca se guarda en memoria. `extendDeadlines` le da a cada parte diez minutos, mucho más que el plazo habitual del servidor.

Por cada parte `file`, `upload.addFile` llama a `Service.Ingest` en `ingest/service.go`.

## Archivo temporal, hash, formato

`Ingest` primero reserva espacio en disco con `Disk.Reserve`, el doble del tamaño cuando el backend activo es el disco local. Después crea `ingest-*` en `DATA_DIR/tmp`.

`Service.receive` copia la parte en él a través de un `io.MultiWriter`, que calcula el SHA-256 por el camino. Un archivo que supera el límite devuelve `ErrTooLarge`.

Los primeros 512 bytes van a `detect`, en `ingest/detect.go`. Un EPUB es un zip cuya primera entrada dice `application/epub+zip`. La extensión solo decide cuando los bytes no pueden.

## Mirar antes de guardar

`Service.add` bloquea la clave de almacenamiento, `books/ab/cd/<sha256>.epub`, durante el resto de la importación. Sin el bloqueo, una importación fallida podría borrar el archivo que una segunda subida del mismo libro acaba de guardar.

Con el bloqueo puesto:

- `checkNew` pregunta al catálogo por el hash. Si lo encuentra, es un `DuplicateError` con el id del libro anterior.
- `checkRoom` compara el tamaño de la biblioteca con su límite.
- `parse` ejecuta `metadata.EPUB{}.Parse`. El archivo vino de un desconocido, así que se recupera de un panic. Unos metadatos ilegibles no son un error.
- `buildDraft`, en `ingest/draft.go`, limpia los valores y rellena los huecos a partir del nombre del archivo.

## Primero el archivo, después el libro

`storeAndImport` llama a `Put` en el backend activo y después a `ImportBook`, en `library/import.go`. El orden es a propósito. Un archivo sin libro es inofensivo. Un libro sin su archivo está roto.

`ImportBook` ejecuta una transacción, en `bookImport.run`:

1. comprueba los géneros;
2. busca o crea los autores, la editorial y la serie por su slug;
3. inserta el libro, lo que también escribe sus vínculos y su texto de búsqueda;
4. inserta una fila en `cover_jobs` con `addCoverJob`, si el archivo tiene portada.

Dos importaciones pueden competir por crear el mismo autor. La perdedora recibe `errLostRace` y la transacción entera se ejecuta otra vez, hasta cinco veces. Si la importación falla del todo, `storeAndImport` borra el archivo nuevo, pero solo cuando ningún libro puede estar usándolo.

Si sale bien, `Service.add` llama a `covers.Wake()` y el handler anota el resultado del archivo.

## La portada, más tarde

La respuesta no espera a la portada. `CoverWorker`, en `ingest/covers.go`, genera una a la vez, porque decodificar una imagen grande gasta mucha memoria.

1. `runDue` le pide a `NextCoverJob` el trabajo pendiente más antiguo.
2. `runJob` guarda el intento **antes** de empezar. Así, una imagen que tumba el servidor no vuelve a ser la primera de inmediato.
3. `readCover` abre el archivo guardado y lo analiza otra vez.
4. `decodeCover` comprueba las dimensiones antes de decodificar.
5. `scaleCover` genera una imagen de 600 píxeles de ancho y otra de 300, guardadas como JPEG.
6. `SetCover` escribe la clave en el libro y borra el trabajo.

Un error de almacenamiento se reintenta más tarde. Una imagen rota se descarta enseguida. Como la cola es una tabla, un reinicio no pierde nada.

El escaneo de una carpeta se incorpora al mismo camino en `Service.Ingest`. Está en `ingest/scanner.go`.
