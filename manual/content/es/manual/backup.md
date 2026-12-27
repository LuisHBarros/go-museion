# Copia de seguridad

Tus libros, tus cuentas y la página de cada quien están en un solo equipo, y los discos mueren. Aquí ves qué copiar, cada cuánto y cómo saber que funciona.

## Qué copiar

- El **volumen de datos**: archivos de libros, portadas y, con SQLite, la base de datos.
- Con PostgreSQL o MySQL, un **volcado** de la base de datos, hecho el mismo día.
- Con [S3](storage.md), el **bucket**, o activa su control de versiones.
- `.env` y tus archivos compose.

## En pocas palabras

Detén el servidor, copia, arráncalo de nuevo. Un archivo de SQLite copiado mientras está en uso puede quedar dañado, así que no te saltes la parada. Tu biblioteca no está disponible mientras dura la copia.

Los comandos exactos están en [Copia de seguridad](../../../../docs/reference/backup.md#backup). Ejecútalos en la carpeta donde está `compose.yaml`. Terminas con `museion-data.tar.gz` y, con otra base de datos, también `museion.sql`.

Después, saca la copia **fuera del equipo**. Una copia en el mismo disco es una segunda copia del mismo mal día.

## Un hábito que conservar

Haz una copia antes de cada [actualización](upgrades.md) y en un día fijo: cada semana si llegan libros a menudo, cada mes si no. Conserva algunas antiguas. Los errores suelen notarse tarde.

## Restaurar

Restaurar reemplaza toda la biblioteca por la de la copia. Toma la base de datos y los archivos del mismo día y sigue [Restaurar](../../../../docs/reference/backup.md#restore). No sigas adelante si un comando falla.

Justo después de arrancar, abre *configuración* y pon **Horas entre limpiezas** en 0, si no lo estaba. La base de datos antigua no conoce los archivos más nuevos, y una limpieza elimina lo que no conoce.

## Ensaya una vez

Una copia que nunca se restauró es una esperanza. En otro equipo, o en una laptop de sobra, sigue la restauración con una copia real. Luego, en ese equipo:

1. Inicia sesión con tu contraseña de siempre.
2. Mira tus libros y sus portadas.
3. Abre un libro y comprueba que esté en la página correcta.

Si tus libros están en S3, no des tus claves de S3 al ensayo. Usaría el mismo bucket que la biblioteca real, y eliminar algo allí eliminaría tus libros. Esos libros no se abrirán en el ensayo; las cuentas y el catálogo igual te dicen que la copia está sana.
