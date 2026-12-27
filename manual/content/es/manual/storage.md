# Libros en S3

Los libros viven en el disco del equipo, y eso está bien. Aquí ves cuándo vale la pena S3 y cómo llevar tus libros allí y traerlos de vuelta.

## Si vale la pena

S3 es una forma de guardar archivos en un *bucket* de un servicio de almacenamiento. Ayuda cuando el disco de tu equipo es demasiado pequeño, o cuando el servicio cuida tus archivos mejor que ese disco. Cuesta dinero u otro programa que atender, una contraseña más y una segunda cosa que respaldar. Si tus libros caben en el disco, quédate ahí.

El servicio puede ser AWS o cualquiera que hable S3. RustFS es un ejemplo que puedes ejecutar tú. La base de datos se queda donde está, y el servidor sigue necesitando algo de disco libre para las subidas.

## Da las claves al servidor

Crea un bucket y una clave que pueda leerlo y escribir en él. Pon la clave en `.env`:

```sh
AWS_ACCESS_KEY_ID=your-key-id
AWS_SECRET_ACCESS_KEY=your-secret
```

Ejecuta `docker compose up -d`. Las claves se quedan en el entorno: nunca entran en la base de datos ni en la aplicación.

## Apunta al bucket

Abre *Gestionar biblioteca*, luego *configuración* y busca **Almacenamiento**.

![La parte de almacenamiento de la configuración, con campos para bucket, región, endpoint y prefijo, y botones para mover libros](../../../shots/storage.light.jpg "Adónde van los libros nuevos.")

Completa **S3 bucket**. Para AWS, completa **S3 región**. Para otro servicio, completa **S3 endpoint**, su dirección web vista desde el contenedor, donde `localhost` es el propio contenedor. Muchos de esos servicios necesitan además *Usar URL de estilo ruta*. **S3 prefijo** es una carpeta opcional dentro del bucket.

Pon **Guardar libros nuevos en** en *S3* y pulsa *Guardar almacenamiento*. El servidor escribe un archivo pequeño de prueba y lo borra. Ves *Guardado* y *En uso s3*. Si falla, ves por qué y no cambia nada.

## Mueve los libros

Los libros nuevos ahora van al bucket. Los anteriores siguen en el disco y se abren igual. Para moverlos, pulsa *Mover a s3* en **Moviendo libros** y confirma. Recarga la página para ver el recuento. Cada archivo se copia y se comprueba antes de eliminar el original.

El camino de vuelta es el mismo: elige *Almacenamiento local*, *Guardar almacenamiento* y luego *Mover a local*. Comprueba antes que haya espacio en el disco.

Un libro que falla se queda donde estaba. Vuelve a iniciar el traslado para reintentarlo. Mientras haya libros en S3, el bucket, el endpoint y el prefijo no se pueden cambiar.

## Archivos sin usar

Una caída o un traslado interrumpido pueden dejar archivos que ningún libro usa. *Buscar archivos sin usar* los cuenta. Recarga y, si hay alguno, *Eliminar archivos sin usar* los borra.

Se fía de la base de datos. Después de [restaurar una copia antigua](backup.md), nunca elimines antes de entender qué se borraría, y nunca dejes que dos bibliotecas compartan bucket y prefijo.

Los detalles están en [Almacenamiento](../../../../docs/reference/storage.md#s3).
