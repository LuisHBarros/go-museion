# Instalar con Docker

Tres comandos, y tu biblioteca está en marcha. Necesitas [Docker con Compose](https://docs.docker.com/compose/install/) y una carpeta vacía.

En Linux, el instalador puede hacer todo esto por ti, incluida la cuenta: consulta [Compose](../../../../docs/reference/deployment.md#compose). Para hacerlo a mano:

## Arranca el servidor

Descarga `compose.yaml` de la [última versión](https://github.com/LuisHBarros/go-museion/releases/latest) en la carpeta. Luego, en esa carpeta:

```sh
docker compose up -d
```

Docker descarga Museion, crea su base de datos y lo arranca. La primera vez tarda un minuto.

## Comprueba que funciona

```sh
curl localhost:8000/health/db
```

Responde `OK`. Si no, `docker compose logs` dice por qué.

## Consigue tu token de configuración

La primera persona que se registra es dueña de la biblioteca, así que Museion quiere una prueba de que eres tú. Imprime un token que solo puede ver quien tiene acceso al equipo:

```sh
docker compose logs server | grep setup_token
```

Copia lo que viene después de `setup_token=`. ¿Reiniciaste el servidor antes de usarlo? Entonces pídelo otra vez: cada arranque imprime uno nuevo.

## Ábrelo

Ve a `http://localhost:8000` **en el mismo equipo**. Ves la portada de la aplicación y un botón que dice *Configurar esta biblioteca*.

> **¿Desde otro dispositivo?** Todavía no te dejará iniciar sesión. El navegador solo guarda tu sesión con HTTPS o en el propio equipo. Es a propósito, y el capítulo sobre HTTPS explica cómo dar a tu biblioteca una dirección propia.
