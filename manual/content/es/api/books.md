# Buscar y abrir libros

Lista los libros, acota la lista, recórrela por páginas y descarga una portada, un archivo o una sola página de un cómic.

Necesitas un token en `$TOKEN`, como en [tu primera petición](index.md).

## Buscar

```sh Libros de Austen o sobre ella
curl -G localhost:8000/library/books \
  -d q=austen \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "items": [
    {
      "id": 1,
      "title": "Pride and Prejudice",
      "authors": ["Jane Austen"],
      "format": "epub",
      "file_url": "/library/books/1/file?uid=1\u0026exp=1798387200\u0026sig=QTpB...",
      "cover_url": "/library/books/1/cover?uid=1\u0026exp=1798387200\u0026sig=JTm_...",
      ...
    }
  ],
  "total": 1
}
```

`q` admite de 2 a 100 caracteres. Todas las palabras deben coincidir con el título, un autor, la serie o la editorial. Las mayúsculas y los acentos no cuentan.

## Filtrar y ordenar

- `format=epub`, `pdf`, `cbz` o `cbr`. Repítelo para admitir varios.
- `author_id`, `series_id`, `publisher_id`, `genre_id`, un id cada uno.
- `sort=title` (por defecto), `newest` o `series`, que necesita un `series_id`.

Los filtros se suman a `q` y entre sí.

```sh Un orden que pide algo más
curl -G localhost:8000/library/books \
  -d sort=series \
  -H "Authorization: Bearer $TOKEN"
```

```json 400 Bad Request
{
  "error": "sort series requires series_id"
}
```

## Recorrer por páginas

`limit` va de 1 a 200, 50 por defecto, y `offset` salta resultados. `total` cuenta todas las coincidencias, así sabes cuándo parar. Este programa imprime la biblioteca entera:

```go list.go
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

const server = "http://localhost:8000"

var client = &http.Client{Timeout: 15 * time.Second}

type book struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Format string `json:"format"`
}

type page struct {
	Items []book `json:"items"`
	Total int    `json:"total"`
}

func get(token string, query url.Values) (p page, err error) {
	req, err := http.NewRequest(http.MethodGet,
		server+"/library/books?"+query.Encode(), nil)
	if err != nil {
		return p, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := client.Do(req)
	if err != nil {
		return p, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return p, fmt.Errorf("list books: %s", res.Status)
	}
	return p, json.NewDecoder(res.Body).Decode(&p)
}

func main() {
	const limit = 200
	for offset := 0; ; offset += limit {
		p, err := get(os.Getenv("TOKEN"), url.Values{
			"limit":  {strconv.Itoa(limit)},
			"offset": {strconv.Itoa(offset)},
		})
		if err != nil {
			log.Fatal(err)
		}
		for _, b := range p.Items {
			fmt.Printf("%d\t%s\t%s\n", b.ID, b.Format, b.Title)
		}
		if offset+len(p.Items) >= p.Total || len(p.Items) == 0 {
			return
		}
	}
}
```

```sh
TOKEN=$TOKEN go run list.go
```

```text
3	epub	Alice's Adventures in Wonderland
6	epub	Emma
4	pdf	Flatland
5	cbz	Little Nemo v01
2	epub	Moby-Dick
1	epub	Pride and Prejudice
```

## Portadas y archivos

`GET /library/books/{id}` devuelve un libro, con los mismos campos que en la lista. Su `file_url` y su `cover_url` son [enlaces firmados](../../../../docs/reference/auth.md#signed-links). Son relativos, así que pon delante la dirección del servidor. En JSON, `\u0026` es un `&`, y tu parser de JSON lo vuelve a convertir.

Un enlace firmado no necesita token, así que sirve como origen de una imagen. Dura de una a dos horas. Vuelve a pedir el libro para obtener uno nuevo.

```sh Una portada, grande
curl -o cover.jpg \
  "localhost:8000/library/books/1/cover?size=600" \
  -H "Authorization: Bearer $TOKEN"
```

`size` es 300 (por defecto) o 600. Un libro sin portada no tiene `cover_url` y responde `404`. Un libro nuevo no la tiene durante un momento, mientras se genera.

La ruta del archivo respeta `Range`, así que puedes reanudar una descarga. Añade `download=1` para obtener el nombre de archivo original.

## Páginas de cómics

Un libro CBZ o CBR tiene además un `pages_url`.

```sh Listar las páginas
curl localhost:8000/library/books/5/pages \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "count": 3,
  "pages": [
    {"index": 0, "name": "001.png", "width": 0, "height": 0},
    ...
  ]
}
```

Un ancho o un alto de 0 significa desconocido. Pide una página en `/library/books/5/pages/0`, contando desde cero. Con el enlace firmado, añade `/0` antes del `?`. Pedir las páginas de un EPUB o un PDF responde `400`.

Todos los parámetros están en [búsqueda de libros](../../../../docs/reference/routes.md#book-search) y [lector](../../../../docs/reference/routes.md#reader).
