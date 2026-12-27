# Sua primeira requisição

Tudo o que o app web faz, o seu programa também pode fazer. A API fala JSON em HTTP puro. Em poucos minutos você vai entrar, listar seus livros e sair.

Você precisa de uma biblioteca rodando em `localhost:8000` e de uma conta nela. Tudo o que você usa aqui é o `curl`, e Go na última parte.

## Obtenha um token

Envie seu nome de usuário e sua senha. O servidor responde com um token e o horário em que ele vence.

```sh Peça um token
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

Guarde o token em uma variável, para não precisar colá-lo toda vez.

```sh
TOKEN=Q3VDK7...
```

Um token vale tanto quanto uma senha enquanto durar. Deixe-o fora do seu código e dos seus logs.

## Use o token

Envie o token no cabeçalho `Authorization`, depois da palavra `Bearer`. Comece perguntando quem você é.

```sh Quem sou eu?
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

Um `role` igual a `sudo` pode mudar a biblioteca. Um `user` só pode ler.

Agora, os livros. Peça os dois mais novos.

```sh Liste os livros mais novos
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

Cada livro tem mais campos que esses; cortamos para economizar espaço. As listas são sempre assim: `items` traz uma página, e `total` conta todos os resultados. Use `limit` e `offset` para percorrê-los. Você também pode [buscar e filtrar](../../../../docs/reference/routes.md#book-search).

Cada livro também vem com um `file_url`. É um [link assinado](../../../../docs/reference/auth.md#signed-links): por uma ou duas horas, ele baixa o arquivo sem token. Então trate-o como um segredo também.

## Quando algo dá errado

Olhe primeiro o código de status. Depois o corpo diz o que aconteceu, em um campo chamado `error`.

Três códigos aparecem bastante. `400` significa que a requisição está errada, como um campo escrito errado ou um número fora do intervalo. `401` significa que o servidor não sabe quem você é. `403` significa que ele sabe, mas você não pode fazer isso.

```sh Uma senha errada
curl -X POST localhost:8000/auth/login \
  -d '{"username": "reader",
       "password": "Wrong-pass-1!"}'
```

```json 401 Unauthorized
{
  "error": "invalid credentials"
}
```

```sh Uma requisição sem token
curl localhost:8000/auth/me
```

```json 401 Unauthorized
{
  "error": "missing bearer token"
}
```

Não repita em loop um login que falhou. Depois de muitas tentativas, o servidor responde `429` e diz em `Retry-After` quanto tempo esperar. Leia sobre o [bloqueio](../../../../docs/reference/auth.md#lockout).

## Quanto tempo dura um token

Um token dura 3 horas, a menos que o proprietário do servidor tenha escolhido outro prazo. Usá-lo na segunda metade da vida o renova, até 30 dias depois de você ter entrado. Quando receber `401`, entre de novo. Os detalhes estão em [sessões](../../../../docs/reference/auth.md#sessions-and-cookies).

## Saia

Quando terminar, encerre a sessão. Não deixe vivo um token de que ninguém precisa.

```sh Saia
curl -i -X POST localhost:8000/auth/logout \
  -H "Authorization: Bearer $TOKEN"
```

```text 204 No Content
(no body)
```

Agora o token morreu.

```sh Tente de novo
curl localhost:8000/auth/me \
  -H "Authorization: Bearer $TOKEN"
```

```json 401 Unauthorized
{
  "error": "invalid or expired token"
}
```

Um token vazou, ou você perdeu um notebook? `DELETE /auth/sessions` encerra de uma vez todas as suas sessões.

## O mesmo em Go

Aqui está o passeio inteiro em um programa: entrar, imprimir os títulos mais novos, sair. Ele só precisa da biblioteca padrão. Uma única função, `call`, faz todas as requisições, então os códigos de status são conferidos em um lugar só.

Cada requisição tem um timeout, para que um servidor mudo não trave seu programa. O `defer` faz você sair mesmo que a listagem dos livros falhe.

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

Salve como `main.go` e rode com a sua conta. A senha vem do ambiente, não do código.

```sh Rode
export MUSEION_USER=reader
read -rs MUSEION_PASSWORD && export MUSEION_PASSWORD
go run main.go
```

```text
Moby-Dick
Pride and Prejudice
```

A segunda linha espera você digitar a senha e não a mostra.

## Para onde ir agora

Veja todas as rotas em [auth](../../../../docs/reference/routes.md#auth) e em [library](../../../../docs/reference/routes.md#library). Para saber de cada campo, peça `/openapi.yaml` ao seu próprio servidor.
