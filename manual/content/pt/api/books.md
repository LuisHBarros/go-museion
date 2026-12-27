# Achar e abrir livros

Liste os livros, filtre a lista, percorra as páginas e baixe uma capa, um arquivo ou uma página de um quadrinho.

Você precisa de um token em `$TOKEN`, como em [sua primeira requisição](index.md).

## Buscar

```sh Livros de Austen ou sobre ela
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

`q` aceita de 2 a 100 caracteres. Cada palavra precisa aparecer no título, em um autor, na série ou na editora. Maiúsculas e acentos não contam.

## Filtrar e ordenar

- `format=epub`, `pdf`, `cbz` ou `cbr`. Repita o parâmetro para aceitar vários.
- `author_id`, `series_id`, `publisher_id`, `genre_id`, um id cada.
- `sort=title` (o padrão), `newest` ou `series`, que precisa de um `series_id`.

Os filtros se somam ao `q` e entre si.

```sh Uma ordenação que pede mais
curl -G localhost:8000/library/books \
  -d sort=series \
  -H "Authorization: Bearer $TOKEN"
```

```json 400 Bad Request
{
  "error": "sort series requires series_id"
}
```

## Percorrer as páginas

`limit` vai de 1 a 200, com 50 como padrão, e `offset` pula resultados. `total` conta todos os resultados, então você sabe quando parar. Este programa imprime a biblioteca inteira:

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

## Capas e arquivos

`GET /library/books/{id}` devolve um livro, com os mesmos campos da lista. O `file_url` e o `cover_url` dele são [links assinados](../../../../docs/reference/auth.md#signed-links). Eles são relativos, então coloque o endereço do servidor na frente. No JSON, `\u0026` é um `&`, e o seu parser de JSON o converte de volta.

Um link assinado não precisa de token, então serve como origem de uma imagem. Ele dura de uma a duas horas. Busque o livro de novo para ter um novo.

```sh Uma capa, grande
curl -o cover.jpg \
  "localhost:8000/library/books/1/cover?size=600" \
  -H "Authorization: Bearer $TOKEN"
```

`size` é 300 (o padrão) ou 600. Um livro sem capa não tem `cover_url` e responde `404`. Um livro novo fica sem capa por um momento, enquanto ela é gerada.

A rota do arquivo respeita `Range`, então você pode retomar um download. Acrescente `download=1` para receber o nome original do arquivo.

## Páginas de quadrinhos

Um livro CBZ ou CBR também tem um `pages_url`.

```sh Liste as páginas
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

Largura ou altura 0 significa desconhecida. Peça uma página em `/library/books/5/pages/0`, contando a partir de zero. Com o link assinado, acrescente `/0` antes do `?`. Pedir as páginas de um EPUB ou de um PDF responde `400`.

Todos os parâmetros estão em [busca de livros](../../../../docs/reference/routes.md#book-search) e [leitor](../../../../docs/reference/routes.md#reader).
