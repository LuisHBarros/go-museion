# Adicionar livros

Envie um arquivo ou vários, leia o que aconteceu com cada um e saiba quando tentar de novo. Só o proprietário do servidor pode fazer isso.

## Um arquivo

```sh Envie um arquivo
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

Agora o livro existe. A capa vem logo depois. EPUB, PDF, CBZ e CBR são aceitos.

## Vários arquivos

Repita `file`. Para dar alguns gêneros a todos, coloque `genre_ids=1,2` **antes** do primeiro arquivo.

```sh Envie quatro arquivos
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

`201` não significa que todos os arquivos entraram. Leia cada resultado. Um `duplicate` é um arquivo que a biblioteca já tem, e `book_id` diz qual é o livro.

## Quando um arquivo falha

Com um único arquivo, a falha dele também é o status da requisição.

```sh Envie um arquivo de texto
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

| Status | Significado | O que fazer |
|---|---|---|
| `413` | o arquivo ou o envio inteiro é grande demais | enviar menos de uma vez |
| `503` | há envios demais em andamento | esperar `Retry-After` segundos |
| `507` | o disco ou a biblioteca está cheio | parar e avisar o proprietário |

Um único arquivo duplicado dá `201`: o livro está lá. Um envio comporta cerca de dez arquivos do maior tamanho permitido.

## Envio em Go

Este programa transmite cada arquivo em fluxo, uma requisição por arquivo, e espera quando o servidor está ocupado.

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

`Expect: 100-continue` faz diferença. Sem ele, um servidor ocupado responde enquanto você ainda está enviando, e você pode ver uma conexão quebrada em vez do `503`.

## Buscar nas pastas do servidor

Se o proprietário definiu [`LIBRARY_PATHS`](../../../../docs/reference/configuration.md), você pode pedir uma busca nessas pastas.

```sh Busque agora
curl -X POST localhost:8000/library/scan \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{"added": 2, "skipped": 0, "failed": 1}
```

A resposta chega quando a busca termina, o que pode demorar muito na primeira vez, então não dê um timeout curto à sua requisição. Se você encerrar a conexão, a busca para. `409` significa que já há uma em andamento.

As regras das buscas estão em [ingestão](../../../../docs/reference/ingest.md#folder-scans).
