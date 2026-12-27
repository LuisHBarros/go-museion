# Preguntas

Lo que la gente pregunta la primera semana, respondido sin ceremonias.

## ¿Qué archivos puede abrir?

EPUB, PDF, CBZ y CBR. No MOBI ni AZW3: al subirlos dice *unsupported format*, y la búsqueda en carpetas los pasa por alto. Conviértelos antes con una herramienta como Calibre.

## ¿Y los libros con protección anticopia?

Museion no quita ni esquiva el DRM. Un archivo protegido de una tienda puede llegar a la biblioteca, pero luego no se abrirá bien. Usa archivos sin protección.

## ¿Otros pueden ver lo que leo?

No en la aplicación. El progreso, los marcadores, los favoritos y las colecciones son tuyos, y los propietarios no los ven. Quien administra el equipo puede abrir la base de datos, como en cualquier servidor. Más en [Personas](people.md#what-stays-private).

## ¿Envía datos a alguien?

No. No hay telemetría ni búsqueda de actualizaciones, y la aplicación web no carga nada de otros sitios. El servidor habla con el servicio S3 y la base de datos que configures. Si abres la configuración sin claves de S3, la biblioteca de S3 puede buscar un rol de tu proveedor de nube.

## ¿Hay aplicación para teléfono?

No. Abre tu biblioteca en el navegador del teléfono. Necesita [HTTPS](https.md).

## ¿Funciona con OPDS o con un Kobo?

No. No hay catálogo OPDS ni sincronización con Kobo. Para leer en un lector electrónico, abre el libro, luego *••• Más*, *Descargar*, y copia el archivo.

## ¿Qué tamaño puede tener?

No hay una cifra probada que prometer. El primer límite es tu disco o tu bucket, y puedes poner el tuyo con `LIBRARY_MAX_GB`.

## ¿Qué idiomas habla?

La aplicación habla English, Português y Español. Sigue a tu navegador, y puedes cambiarlo en el menú bajo tu nombre. Este manual está en los mismos tres idiomas.

## Vengo de Calibre. ¿Qué pasa?

Apunta una [búsqueda en carpetas](folders.md) a tu biblioteca de Calibre. Museion añade los archivos EPUB, PDF, CBZ y CBR, y deja la carpeta como estaba.

Lee lo que hay dentro de cada archivo, incluida la serie que Calibre escribe en un EPUB. No lee la base de datos de Calibre, `metadata.opf` ni `cover.jpg`. Los cambios que solo están ahí no vienen. Un libro guardado en dos formatos llega dos veces.

## ¿Mi familia puede tener cuentas?

Sí, y debería. Cada persona tiene su propia página en cada libro. Consulta [Personas](people.md).
