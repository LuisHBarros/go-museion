# Montar el taller

Clonaste el repositorio y sabes algo de Go. Al final de este capítulo tendrás el servidor y la aplicación web en marcha, una cuenta propia y todas las comprobaciones pasando en tu máquina.

## Qué instalar

- **Go**, la versión de la línea `go` de [`go.mod`](../../../../go.mod). Ahora es la 1.27.5.
- **Node 26**, con npm, para la aplicación web.
- **make** y un **compilador de C** como `gcc`. Las pruebas se ejecutan con el detector de carreras, que lo necesita.
- **golangci-lint**, para el lint completo. Mira [las trampas](#traps) más abajo.

Si usas [mise](https://mise.jdx.dev), `mise install` lee [`mise.toml`](../../../../mise.toml) y te consigue Go y Node. No necesitas Docker ni un servidor de base de datos: para desarrollar se usa SQLite.

## Ejecutar la API

Ejecuta esto en la raíz del repositorio:

```sh
cp .env.example .env
make migrate-up
```

El último comando imprime una línea `applied` por cada migración, desde `applied 0001_auth` en adelante, y termina así:

```text Deberías ver
sqlite: 19 migration(s) applied
```

El número crece con el proyecto. Ahora arranca el servidor:

```sh
make start
```

Registra una advertencia que trae un `setup_token`, y después `msg="Starting server" addr=[::]:8000`. Déjalo en marcha. En una segunda terminal, pregúntale cómo está:

```sh
curl localhost:8000/health/db
```

Responde `OK`.

## Ejecutar la aplicación web al lado

En esa segunda terminal:

```sh
cd web
npm ci
npm run dev
```

Vite avisa que está listo y muestra una dirección `Local:`, normalmente `http://localhost:5173/`. Sirve la aplicación web y pasa las peticiones de la API al puerto 8000. Los cambios en `web/src` se ven al momento. Tras un cambio en Go, detén `make start` y vuelve a ejecutarlo.

La próxima vez basta con `make web-dev` desde la raíz.

## Crear la primera cuenta

Abre la dirección `Local:`. La portada dice *Esta biblioteca es nueva y aún no tiene cuentas.* Pulsa **Configurar esta biblioteca**.

Copia el valor que sigue a `setup_token=` en la terminal del servidor y pégalo en **Token de configuración**. Escribe un nombre de usuario, un correo y una contraseña. La contraseña necesita al menos seis caracteres, con una letra, un dígito y un símbolo.

Pulsa **Crear la primera cuenta**. Ya iniciaste sesión, y la página dice *Tus estantes están vacíos*. Esta cuenta es la `sudo`: puede hacerlo todo.

¿Perdiste el token? Reinicia el servidor. Mientras no exista ninguna cuenta, cada arranque imprime uno nuevo.

## Ejecutar una prueba y después todas las comprobaciones

Empieza con una sola prueba:

```sh
go test ./internal/modules/auth -run TestLastSudoIsProtected -race -v
```

Entre las líneas del registro verás `--- PASS: TestLastSudoIsProtected`, después `PASS` y una línea `ok` para el paquete. Las pruebas de la aplicación completa están en el paquete raíz:

```sh
go test . -run TestEveryRouteIsGuarded -race
```

Imprime una línea que empieza por `ok`. Antes de hacer push, ejecuta lo que CI ejecuta para tu parte del código:

```sh
make lint
make cover-check
make web-check
```

- `make lint` muestra `No vulnerabilities found.` y, al final, `0 issues.` Necesita la red para descargar algunas de sus herramientas.
- `make cover-check` ejecuta todas las pruebas y termina con una línea como `total coverage: 92.7% (minimum 65%)`.
- `make web-check` comprueba la aplicación web: tipos, lint, pruebas, build y límites de tamaño.

CI también ejecuta [las pruebas en el navegador](../../../../docs/reference/architecture.md#web-app) y las pruebas sobre [PostgreSQL y MySQL](../../../../docs/reference/development.md#postgresql-and-mysql).

## Trampas

**El lint que no se ejecutó.** Sin golangci-lint, `make lint` igual termina bien. Solo imprime `golangci-lint not installed, skipped`. Instala la versión que usa CI:

```sh
go -C tools install github.com/golangci/golangci-lint/v2/cmd/golangci-lint
```

Queda en `$(go env GOPATH)/bin`, que debe estar en tu `PATH`.

**El binario sin aplicación web.** `make build` por sí solo produce un binario con la API nada más: su `/` responde `404`. Compila antes la aplicación web:

```sh
make web
make build
```

**Iniciar sesión desde otro dispositivo.** La cookie de sesión necesita HTTPS fuera de `localhost`. Sobre HTTP sin cifrar, el inicio de sesión se rechaza con *logging in from a browser needs HTTPS*.

**Otro puerto.** El proxy de Vite espera la API en el puerto 8000. Si cambias `PORT`, cambia también [`web/vite.config.ts`](../../../../web/vite.config.ts).

## Por dónde seguir

Lee cómo pueden [hablarse los módulos](../../../../docs/reference/architecture.md#module-boundaries) antes de escribir código, y [qué debe cambiar junto](../../../../docs/reference/development.md#changing-the-code) antes de abrir un pull request. Todos los objetivos están en [Objetivos de make](../../../../docs/reference/development.md#make-targets).
