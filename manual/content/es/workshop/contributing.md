# Enviar un cambio

Qué ejecutar antes de hacer push, qué ejecutará CI después y cómo enseñarle al linter un error que no quieres ver dos veces.

Este repositorio todavía no tiene guía de contribución ni archivo de licencia. Esta página solo describe lo que sus comprobaciones exigen.

## Trabaja en una rama

CI se ejecuta en cada pull request, en los push a `master`, en las etiquetas de versión y por la noche. Un push a `master` además publica la imagen `edge`, así que deja tu trabajo en una rama hasta que esté revisado.

## Comprueba antes de hacer push

```sh
make tidy-check
make lint
make cover-check
make web-check
make manual manual-check
```

`tidy-check` falla si `go.mod` o `go.sum` cambian con `go mod tidy`. `lint` debe terminar con `0 issues.` Si dice `golangci-lint not installed, skipped`, no has pasado el lint. [El taller](index.md#traps) explica cómo instalarlo. La última línea construye este manual, y encuentra enlaces rotos y rutas que no existen.

`make lint` es más que un linter. También comprueba:

- los límites entre módulos (`scripts/check-modules.sh`);
- que el árbol del proyecto de la página de arquitectura enumere todos los paquetes;
- los archivos compose, el Dockerfile y las actions fijadas;
- el código muerto y las vulnerabilidades conocidas.

## Qué añade CI

Además de tus comandos, ejecuta las pruebas en el navegador, las pruebas en PostgreSQL y MySQL, las reglas de alerta de Prometheus y las pruebas de S3. Construye la imagen para `amd64` y `arm64` y la arranca con cada base de datos. Todo está en [`ci.yml`](../../../../.github/workflows/ci.yml).

## Qué tiene un buen pull request

- Un solo cambio, con sus pruebas.
- Todo lo que [debe cambiar junto](../../../../docs/reference/development.md#changing-the-code): una ruta y su especificación, una variable y `.env.example`, un paquete nuevo y el árbol del proyecto.
- Toda dependencia directa nueva, añadida a la lista `depguard` de `.golangci.yml`. Sin eso, el lint falla. Pregúntate antes si la necesitas.
- Documentación que diga lo que el código hace ahora.

## Las reglas de lint propias del proyecto

[`lint/rules.go`](../../../../lint/rules.go) tiene reglas que ningún linter ya hecho trae. Cada una viene con un comentario que explica por qué. Algunas:

| Regla | Exige |
|---|---|
| `constantSQL` | consultas que sean constantes, con los valores ligados a `?` |
| `savedTime` | `db.Now()` en los módulos |
| `limitWithoutLock` | un límite contado con un método `...ForUpdate` |
| `noModTime` | archivos servidos sin su fecha de modificación |
| `noURLInLogs` | nada de query strings en los registros: llevan firmas de enlaces |

## Añadir una regla

Cuando una revisión encuentre un error real, intenta atrapar toda su especie. Una regla es una función que recibe un `dsl.Matcher`:

```go
func savedTime(m dsl.Matcher) {
	m.Import("time")

	m.Match(`time.Now().UTC()`).
		Where(m.File().PkgPath.Matches(`/internal/modules/`) && !m.File().Name.Matches(`_test\.go$`)).
		Report(`use db.Now(), which has the precision that the databases keep`)
}
```

Escribe el comentario encima, incluido lo que la regla no ve. Después limpia la caché, o leerás resultados viejos:

```sh
golangci-lint cache clean
make lint
```

Rompe la regla a propósito una vez y comprueba que protesta. Una regla que nunca ha saltado quizá no salte nunca. Si un patrón no puede expresar el error, escribe en su lugar una prueba o un script en `scripts/`.

## Traducir un capítulo

El manual está en inglés, portugués y español. Una traducción es un archivo con el mismo nombre en la carpeta de su idioma, como `manual/content/pt/manual/install.md`. Si no la hay, el sitio muestra el capítulo en inglés y lo avisa. La referencia solo está en inglés.

`make manual` compara cada traducción con el capítulo en inglés. El código, las secciones, las imágenes y las direcciones de los enlaces deben ser iguales, para que un comando no pueda estar bien en un idioma y desactualizado en otro. Cuando cambies alguna de estas cosas en inglés, cámbiala también en los demás idiomas.

Usa las palabras que muestra la aplicación. Están en `web/src/messages.ts`.
