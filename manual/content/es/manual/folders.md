# Carpetas y búsquedas

¿Ya tienes un estante de archivos en el equipo? Museion puede leer esa carpeta y añadir lo que encuentre, sin tocar ni uno solo de sus archivos.

## Muéstrale la carpeta

El servidor funciona en un contenedor, así que solo ve lo que le entregas. En la carpeta donde está `compose.yaml`, crea `compose.override.yaml`, con tu propia ruta a la izquierda:

```yaml
services:
  server:
    volumes: ["/path/to/books:/library:ro"]
```

`:ro` significa solo lectura. Luego añade esta línea a `.env`, en la misma carpeta:

```sh
LIBRARY_PATHS=/library
```

`LIBRARY_PATHS` lleva la ruta dentro del contenedor, la del lado derecho. Para varias carpetas, monta cada una y sepáralas con comas.

Aplica el cambio:

```sh
docker compose up -d
```

Docker vuelve a crear el servidor. Cualquier usuario del equipo debe poder leer los archivos, porque Museion no se ejecuta como root.

## Busca ahora

En la aplicación, abre tu nombre y luego *Gestionar biblioteca*. En **Carpetas del servidor**, pulsa *Buscar ahora*. Ves *Buscando…* y al final un recuento: añadidos, ya en la biblioteca, con errores.

Deja la pestaña abierta hasta que aparezca el recuento. La primera búsqueda en una carpeta grande tarda un rato, y cerrar la pestaña la detiene.

La búsqueda recorre también las carpetas que haya dentro de tu carpeta. Toma archivos EPUB, PDF, CBZ y CBR, y pasa por alto todo lo demás, los archivos ocultos y los enlaces dentro de la carpeta.

Los libros añadidos se copian a la biblioteca. Necesitas espacio en disco para esa segunda copia.

## Que busque solo

Abre *configuración* y completa **Minutos entre búsquedas en carpetas**: al menos 15, o 0 para desactivar las búsquedas programadas. Pulsa *Guardar configuración*. A partir de ahí, los archivos nuevos aparecen sin que hagas nada.

Deja el campo vacío para seguir `SCAN_INTERVAL` de `.env`, por ejemplo `SCAN_INTERVAL=6h`. Sin ninguno de los dos, no se busca nada hasta que lo pidas.

## Lo que la búsqueda no hace

No replica la carpeta. Un archivo que cambias allí llega como un libro nuevo, junto al anterior. Un archivo que quitas de allí sigue en la biblioteca.

Y un libro que eliminas en la aplicación, mientras su archivo sigue en la carpeta, vuelve con la siguiente búsqueda. Para deshacerte de él, quita primero el archivo de la carpeta.

El resto de las reglas está en [Ingesta](../../../../docs/reference/ingest.md#folder-scans).
