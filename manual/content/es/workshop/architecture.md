# Cómo encaja todo

Un paseo desde `main()` hasta una consulta SQL. Al terminar sabrás qué carpeta abrir para cada cambio y qué imports rechaza el build.

## Un binario, un solo lugar de conexión

El servidor es un único programa en Go. [`main.go`](../../../../main.go) es el único archivo que conoce todos los módulos. Ábrelo y busca dos funciones.

- `run` carga la configuración, abre la base de datos, comprueba las migraciones, arranca el servidor HTTP y las tareas en segundo plano, y los vuelve a detener.
- `newApp` construye cada servicio, los pasa unos a otros, registra todas las rutas y devuelve el handler y `runJobs`.

Lee `newApp` de arriba abajo una vez. Es larga, y es el mapa. Las pruebas del paquete raíz también la llaman, así que lo que prueban es lo que se ejecuta.

## Módulos

El código se reparte en `internal/modules`:

| Carpeta | De qué se encarga |
|---|---|
| `auth` | usuarios, sesiones, roles, enlaces firmados, el registro de auditoría |
| `library` | libros, autores, géneros, editoriales, series |
| `ingest` | convertir un archivo en un libro, y su portada |
| `collections` | colecciones y favoritos |
| `reading` | progreso y marcadores |
| `settings` | lo que el propietario cambia en tiempo de ejecución, y mover archivos entre backends |

Un módulo solo puede importar otro a través de su paquete `api`, también en las pruebas. `ingest` crea libros mediante `library/api.Catalog` y nunca importa `library`. Prueba hacerlo mal y `make lint-modules` señala el import.

`internal/platform` es la fontanería que cualquier módulo puede usar: `db`, `storage`, `httpjson`, `limit` y más. No tiene reglas sobre libros ni usuarios.

## Las guardas se pasan desde fuera

Ningún módulo importa `auth` para proteger una ruta. Cada handler tiene un método `Routes` que recibe la guarda como argumento, y `newApp` la elige:

```go main.go
libraryHandler.Routes(mux, authHandler.RequireLibrary, requireSudo)
```

La primera guarda envuelve las lecturas; la segunda, las escrituras. `requireSudo` es un pequeño closure sobre `authHandler.RequireRole`. Cuando un handler necesita saber quién pregunta, llama a `PrincipalFrom` de `auth/api`.

Así, una prueba dentro de un módulo puede usar una guarda sustituta. También significa que esa prueba no puede decirte si `main.go` eligió la correcta. De eso se encarga `TestEveryRouteIsGuarded`, en el paquete raíz.

## Capas dentro de un módulo

| Archivo | Tarea |
|---|---|
| `handler.go` | leer la petición, llamar al servicio, convertir errores en códigos de estado |
| `service.go` | reglas y transacciones |
| `repository.go` | SQL |
| archivos de entidades | constructores como `NewProgress` que validan |

El módulo `library` se salta un poco este esquema. Un único `Repository` genérico sirve a los cinco recursos, y `table.go` describe sus tablas.

## Adónde va una petición

Por ejemplo, `GET /library/books/5`.

1. `accesslog.Middleware` le asigna un id de petición y la registra al final.
2. `cors.Middleware` responde a los navegadores de otros orígenes, si hay alguno configurado.
3. El `http.ServeMux` busca el patrón que coincide.
4. `RequireLibrary` comprueba el token o la cookie, y permite que la respuesta lleve enlaces firmados.
5. El método `get` de `resource` en `library/handler.go` llama al catálogo.
6. El repositorio ejecuta la consulta, y `httpjson.Write` envía la respuesta.

## Qué corre junto a las peticiones

`runJobs` arranca cuatro tareas: el generador de portadas, la limpieza de sesiones, el escáner de carpetas y la tarea de ajustes que limpia y mueve archivos. Se detienen cuando se detiene el servidor.

Para ver el árbol completo del proyecto y el diagrama de dependencias, consulta [Arquitectura](../../../../docs/reference/architecture.md). Después, sigue [una subida](upload.md) a través de estas capas.
