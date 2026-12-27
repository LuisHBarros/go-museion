# Tu primera petición

Todo lo que hace la aplicación web, también puede hacerlo tu programa. La API habla JSON sobre HTTP corriente. En unos minutos iniciarás sesión, listarás tus libros y cerrarás la sesión.

Necesitas una biblioteca en marcha en `localhost:8000` y una cuenta en ella. Aquí solo usarás `curl`, y Go para la última parte.

## Consigue un token

Envía tu nombre de usuario y tu contraseña. El servidor responde con un token y la hora a la que caduca.

```sh Pedir un token
curl -X POST localhost:8000/auth/login \
  -d '{"username": "reader",
       "password": "Sample-pass-1!"}'
```

```json 200 OK
{
  "token": "Q3VDK7...",
  "expires_at": "2026-12-27T16:52:43.923907Z"
}
```

Guarda el token en una variable, para no tener que pegarlo cada vez.

```sh
TOKEN=Q3VDK7...
```

Un token es una contraseña mientras dure. Mantenlo fuera de tu código y de tus registros.

## Úsalo

Envía el token en la cabecera `Authorization`, después de la palabra `Bearer`. Empieza por preguntar quién eres.

```sh ¿Quién soy?
curl localhost:8000/auth/me \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "server_name": "Museion",
  "id": 1,
  "username": "reader",
  "email": "reader@example.com",
  "role": "sudo",
  "created_at": "2026-12-27T13:52:41.83536Z"
}
```

Un `role` igual a `sudo` puede cambiar la biblioteca. Un `user` solo puede leerla.

Ahora los libros. Pide los dos más nuevos.

```sh Listar los libros más nuevos
curl -G localhost:8000/library/books \
  -d sort=newest -d limit=2 \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "items": [
    {
      "id": 2,
      "title": "Moby-Dick",
      "authors": ["Herman Melville"],
      "format": "epub",
      ...
    },
    {
      "id": 1,
      "title": "Pride and Prejudice",
      "authors": ["Jane Austen"],
      "format": "epub",
      ...
    }
  ],
  "total": 2
}
```

Cada libro tiene más campos que estos; los recortamos para ahorrar espacio. Las listas siempre son así: `items` contiene una página y `total` cuenta todas las coincidencias. Usa `limit` y `offset` para recorrerlas. También puedes [buscar y filtrar](../../../../docs/reference/routes.md#book-search).

Cada libro trae además un `file_url`. Es un [enlace firmado](../../../../docs/reference/auth.md#signed-links): durante una o dos horas descarga el archivo sin token. Así que trátalo también como un secreto.

## Cuando algo sale mal

Mira primero el código de estado. Después, el cuerpo dice qué pasó, en un campo llamado `error`.

Tres códigos aparecen a menudo. `400` significa que la petición está mal, por ejemplo un campo mal escrito o un número fuera de rango. `401`, que el servidor no sabe quién eres. `403`, que te conoce, pero no puedes hacer eso.

```sh Una contraseña incorrecta
curl -X POST localhost:8000/auth/login \
  -d '{"username": "reader",
       "password": "Wrong-pass-1!"}'
```

```json 401 Unauthorized
{
  "error": "invalid credentials"
}
```

```sh Una petición sin token
curl localhost:8000/auth/me
```

```json 401 Unauthorized
{
  "error": "missing bearer token"
}
```

No reintentes en bucle un inicio de sesión fallido. Tras demasiados intentos, el servidor responde `429` y te dice en `Retry-After` cuánto esperar. Lee sobre el [bloqueo](../../../../docs/reference/auth.md#lockout).

## Cuánto dura un token

Un token dura 3 horas, salvo que el propietario del servidor haya elegido otra duración. Usarlo en la segunda mitad de su vida lo renueva, hasta 30 días después de iniciar sesión. Cuando recibas un `401`, vuelve a iniciar sesión. Los detalles están en [sesiones](../../../../docs/reference/auth.md#sessions-and-cookies).

## Cierra la sesión

Cuando termines, cierra la sesión. No dejes vivo un token que nadie necesita.

```sh Cerrar sesión
curl -i -X POST localhost:8000/auth/logout \
  -H "Authorization: Bearer $TOKEN"
```

```text 204 No Content
(no body)
```

El token ya está muerto.

```sh Probarlo otra vez
curl localhost:8000/auth/me \
  -H "Authorization: Bearer $TOKEN"
```

```json 401 Unauthorized
{
  "error": "invalid or expired token"
}
```

¿Se filtró un token o perdiste un portátil? `DELETE /auth/sessions` termina todas tus sesiones, de una vez.

## Lo mismo en Go

Aquí está el recorrido completo en un solo programa: iniciar sesión, imprimir los títulos más nuevos y cerrar la sesión. Solo necesita la biblioteca estándar. Una función, `call`, hace todas las peticiones, así los códigos de estado se comprueban en un único lugar.

Cada petición tiene un plazo, para que un servidor mudo no deje colgado tu programa. El `defer` cierra tu sesión aunque falle el listado de libros.

```go main.go
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"
)

const server = "http://localhost:8000"

var client = &http.Client{Timeout: 15 * time.Second}

// call sends one request. It decodes the answer into out,
// if there is one to decode.
func call(method, path, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, server+path, body)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode >= 300 {
		var failure struct {
			Error string `json:"error"`
		}
		// A proxy in between may not answer in JSON.
		_ = json.NewDecoder(res.Body).Decode(&failure)
		return fmt.Errorf("%s %s: %s %s",
			method, path, res.Status, failure.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func run() error {
	login := map[string]string{
		"username": os.Getenv("MUSEION_USER"),
		"password": os.Getenv("MUSEION_PASSWORD"),
	}
	var session struct {
		Token string `json:"token"`
	}
	err := call("POST", "/auth/login", "", login, &session)
	if err != nil {
		return err
	}
	defer func() {
		err := call("POST", "/auth/logout", session.Token, nil, nil)
		if err != nil {
			log.Println(err)
		}
	}()

	var books struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
	}
	err = call("GET", "/library/books?sort=newest&limit=10",
		session.Token, nil, &books)
	if err != nil {
		return err
	}
	for _, book := range books.Items {
		fmt.Println(book.Title)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
```

Guárdalo como `main.go` y ejecútalo con tu propia cuenta. La contraseña viene del entorno, no del código.

```sh Ejecutarlo
export MUSEION_USER=reader
read -rs MUSEION_PASSWORD && export MUSEION_PASSWORD
go run main.go
```

```text
Moby-Dick
Pride and Prejudice
```

La segunda línea espera a que escribas la contraseña, y no la muestra.

## Por dónde seguir

Mira todas las rutas de [auth](../../../../docs/reference/routes.md#auth) y de [la biblioteca](../../../../docs/reference/routes.md#library). Para conocer cada campo, pide a tu propio servidor `/openapi.yaml`.
