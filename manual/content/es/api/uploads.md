# Añadir libros

Envía un archivo o muchos, lee qué pasó con cada uno y aprende cuándo reintentar. Solo el propietario del servidor puede hacerlo.

## Un archivo

```sh Subir un archivo
curl localhost:8000/library/books/upload \
  -H "Authorization: Bearer $TOKEN" \
  -F file=@pride-and-prejudice.epub
```

```json 201 Created
{
  "results": [
    {"name": "pride-and-prejudice.epub", "book_id": 1}
  ]
}
```

El libro ya existe. Su portada llega un momento después. Se aceptan EPUB, PDF, CBZ y CBR.

## Varios archivos

Repite `file`. Para asignar géneros a todos, pon `genre_ids=1,2` **antes** del primer archivo.

```sh Subir cuatro archivos
curl localhost:8000/library/books/upload \
  -H "Authorization: Bearer $TOKEN" \
  -F file=@moby-dick.epub \
  -F file=@alice.epub \
  -F file=@pride-and-prejudice.epub \
  -F file=@notes.txt
```

```json 201 Created
{
  "results": [
    {"name": "moby-dick.epub", "book_id": 2},
    {"name": "alice.epub", "book_id": 3},
    {"name": "pride-and-prejudice.epub", "book_id": 1, "error": "duplicate"},
    {"name": "notes.txt", "error": "unsupported format"}
  ]
}
```

`201` no significa que hayan entrado todos los archivos. Lee cada resultado. Un `duplicate` es un archivo que la biblioteca ya tiene, y `book_id` dice qué libro es.

## Cuando un archivo falla

Con un solo archivo, su fallo es también el estado de la petición.

```sh Subir un archivo de texto
curl localhost:8000/library/books/upload \
  -H "Authorization: Bearer $TOKEN" \
  -F file=@notes.txt
```

```json 415 Unsupported Media Type
{
  "error": "unsupported format",
  "results": [
    {"name": "notes.txt", "error": "unsupported format"}
  ]
}
```

| Estado | Significado | Qué hacer |
|---|---|---|
| `413` | el archivo o la subida completa son demasiado grandes | envía menos de una vez |
| `503` | hay demasiadas subidas en curso | espera los segundos de `Retry-After` |
| `507` | el disco o la biblioteca están llenos | detente y avisa al propietario |

Un solo archivo duplicado da `201`: el libro está ahí. En una subida caben unos diez archivos del tamaño máximo permitido.

## Subir desde Go

Esto transmite cada archivo en streaming, una petición por archivo, y espera cuando el servidor está ocupado.

```go upload.go
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const server = "http://localhost:8000"

// An upload takes as long as the file is big.
var client = &http.Client{Timeout: 10 * time.Minute}

var errBusy = errors.New("server is busy")

type result struct {
	Name   string `json:"name"`
	BookID int64  `json:"book_id"`
	Error  string `json:"error"`
}

// upload sends one file. It streams it, so a large book
// is never held in memory.
func upload(token, path string) (res result, wait time.Duration, err error) {
	file, err := os.Open(path)
	if err != nil {
		return res, 0, err
	}
	defer file.Close()

	body, pipe := io.Pipe()
	form := multipart.NewWriter(pipe)
	req, err := http.NewRequest(http.MethodPost,
		server+"/library/books/upload", body)
	if err != nil {
		return res, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", form.FormDataContentType())
	// Ask first, so a busy server answers before the file is sent.
	req.Header.Set("Expect", "100-continue")

	go func() {
		part, err := form.CreateFormFile("file", filepath.Base(path))
		if err == nil {
			_, err = io.Copy(part, file)
		}
		if err == nil {
			err = form.Close()
		}
		_ = pipe.CloseWithError(err)
	}()

	reply, err := client.Do(req)
	if err != nil {
		return res, 0, err
	}
	defer reply.Body.Close()

	if reply.StatusCode == http.StatusServiceUnavailable {
		seconds, err := strconv.Atoi(reply.Header.Get("Retry-After"))
		if err != nil {
			seconds = 30
		}
		return res, time.Duration(seconds) * time.Second, errBusy
	}
	var answer struct {
		Error   string   `json:"error"`
		Results []result `json:"results"`
	}
	if err := json.NewDecoder(reply.Body).Decode(&answer); err != nil {
		return res, 0, fmt.Errorf("%s: %w", reply.Status, err)
	}
	if len(answer.Results) == 0 {
		return res, 0, fmt.Errorf("%s: %s", reply.Status, answer.Error)
	}
	return answer.Results[0], 0, nil
}

func main() {
	token := os.Getenv("TOKEN")
	for _, path := range os.Args[1:] {
		res, wait, err := upload(token, path)
		for try := 1; errors.Is(err, errBusy) && try < 5; try++ {
			time.Sleep(wait)
			res, wait, err = upload(token, path)
		}
		switch {
		case err != nil:
			log.Fatalf("%s: %v", path, err)
		case res.Error == "":
			fmt.Printf("%s: added as book %d\n", res.Name, res.BookID)
		default:
			fmt.Printf("%s: %s\n", res.Name, res.Error)
		}
	}
}
```

```sh
TOKEN=$TOKEN go run upload.go emma.epub notes.txt
```

```text
emma.epub: added as book 6
notes.txt: unsupported format
```

`Expect: 100-continue` importa. Sin él, un servidor ocupado responde mientras todavía estás enviando, y puede que veas una conexión rota en lugar del `503`.

## Escanear las carpetas del servidor

Si el propietario definió [`LIBRARY_PATHS`](../../../../docs/reference/configuration.md), puedes pedir que se escaneen.

```sh Escanear ahora
curl -X POST localhost:8000/library/scan \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{"added": 2, "skipped": 0, "failed": 1}
```

La respuesta llega cuando termina el escaneo, que la primera vez puede tardar muchísimo, así que no le pongas un plazo corto a la petición. Si cortas la conexión, el escaneo se detiene. `409` significa que ya hay uno en marcha.

Las reglas de los escaneos están en [ingesta](../../../../docs/reference/ingest.md#folder-scans).
