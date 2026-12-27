# La primera cuenta

Una biblioteca nueva no tiene cuentas. En un minuto tienes la primera, la cuenta que manda en la casa.

## Abre la página inicial

Ve a la dirección de tu biblioteca, o a `http://localhost:8000` en el equipo que la ejecuta. Pulsa *Configurar esta biblioteca*. Debajo de esas mismas palabras se abre un formulario.

![El formulario de la primera cuenta, con campos para el token de configuración, nombre de usuario, correo y contraseña](../../../shots/setup.light.jpg "La primera cuenta pide una cosa más: el token de configuración.")

## Complétalo

1. **Token de configuración.** El que el servidor imprimió en su registro. [Instalar con Docker](install.md) explica cómo encontrarlo.
2. **Nombre de usuario.** De 4 a 64 caracteres: de `a` a `z`, números, `_`, `.` y `-`. Sin espacios ni acentos. Las mayúsculas pasan a minúsculas.
3. **Correo electrónico.** Cada dirección puede tener una sola cuenta.
4. **Contraseña.** Al menos seis caracteres, con una letra, un número y un símbolo. *Mostrar* te deja revisar lo que escribiste.

Pulsa *Crear la primera cuenta*. Ya tienes la sesión iniciada y ves *Tus estantes están vacíos*, con un botón para *Añadir libros*. Es lo que tiene que pasar.

Si el formulario protesta, lee la línea roja. Señala un problema cada vez.

Tu sesión queda en una cookie que el navegador solo guarda con HTTPS o en el propio equipo del servidor. Por eso, desde otro dispositivo con una dirección `http://` sin cifrar no puedes iniciar sesión. Consulta [HTTPS](https.md).

## Qué es el propietario

Esta primera cuenta es el *Propietario*. Un propietario añade, edita y elimina libros, crea cuentas para otras personas y cambia la configuración del servidor. Los demás son *Lector*, y leen. Consulta [Personas](people.md).

El token existe porque la primera cuenta recibe todo esto. Sin él, quien encontrara antes tu servidor nuevo podría quedarse con ella.

Hay algo de lo que ocuparse: **no existe el enlace "olvidé mi contraseña"**, ni un comando que la restablezca. Otro propietario puede ponerte una contraseña nueva. Si eres el único propietario, guarda la contraseña en un lugar seguro.

## Un token perdido

No pierdes nada. Mientras no exista ninguna cuenta, reinicia el servidor y vuelve a leer el registro:

```sh
docker compose restart
docker compose logs server | grep setup_token
```

Cada arranque imprime un token nuevo, así que toma el último. Los anteriores ya no sirven.

Si prefieres elegir tú el token, define `SETUP_TOKEN`, de al menos 16 caracteres, antes de que arranque el servidor. Consulta [Primera cuenta](../../../../docs/reference/auth.md#first-account).

Cuando ya existe la primera cuenta, el token no hace nada. Las personas nuevas no pueden registrarse por su cuenta a menos que abras el registro.

Siguiente: [añade tus primeros libros](first-books.md).
