# Configuración

Unos pocos ajustes cambian cómo se comporta tu biblioteca, sin reiniciar. Los valores predeterminados son sensatos. Aquí ves cuándo conviene cambiarlos.

Abre tu nombre, luego *Gestionar biblioteca* y luego *configuración*. Cambia lo que necesites y pulsa *Guardar configuración*. Ves *Guardado*.

![La página de configuración, con el nombre de la biblioteca, el registro, los límites y los tiempos escritos como frases cortas](../../../shots/server-settings.light.jpg "Ajustes que se leen como frases.")

## El nombre

**La biblioteca se llama** define el nombre que aparece arriba en la aplicación. Ponle el de tu familia, tu departamento o tu gato.

## Quién puede registrarse

**El registro está** *cerrado* o *abierto*. Déjalo cerrado y [añade tú a las personas](people.md). Ábrelo una tarde si muchos quieren entrar y luego ciérralo.

## Archivos grandes

**Tamaño máximo del archivo en MB** importa cuando se rechaza un cómic grande. Puedes subirlo hasta `UPLOAD_MAX_MB` de `.env`, que es 1024 si no lo defines. Para más, sube primero ese valor y ejecuta `docker compose up -d`. Vacío significa: usar ese valor.

## Búsquedas en carpetas

**Minutos entre búsquedas en carpetas** es para las [carpetas escaneadas](folders.md). En la mayoría de las casas, una vez por hora o menos sobra.

## Seguir con la sesión

**Horas por sesión** es 3. Una sesión en uso se renueva sola, hasta 30 días después de iniciarla, así que esto es sobre todo cuánto tiempo sigue abierta en un dispositivo sin uso. Si tu tableta pide la contraseña cada fin de semana, súbelo. El cambio vale a partir del siguiente inicio de sesión.

## Contraseñas erróneas

**Intentos de contraseña incorrecta permitidos** (5) y **Minutos de bloqueo** (15) frenan a quien intenta adivinar. Sube un poco el primero en una casa de mecanógrafos optimistas. No lo subas mucho en una biblioteca accesible desde internet.

## Cómics en equipos pequeños

**Memoria para cómics en MB** limita la memoria que pueden ocupar las páginas de cómic, 200 por defecto. Súbelo si quienes leen cómics ven que el servidor responde que está ocupado. Bájalo en un equipo muy pequeño.

## Limpieza

**Horas entre limpiezas** es 0, es decir, desactivada. Una limpieza elimina los archivos que ningún libro usa. Lee [sobre los archivos sin usar](storage.md#unused-files) antes de activarla, y ponla en 0 justo después de [restaurar una copia de seguridad](backup.md), o los libros más nuevos podrían eliminarse como si no se usaran.

Todos los rangos están en [Opciones del servidor](../../../../docs/reference/settings.md#options).
