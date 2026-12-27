# Progresso e marcadores

Salve onde um leitor está, para que outro aparelho continue dali, e marque lugares para voltar depois. Cada usuário vê apenas os seus.

## Diga onde você está

Uma gravação tem um `locator`, o lugar exato, e um `percent` de 0 a 1. O locator depende do formato:

| Formato | Locator | Conta a partir de |
|---|---|---|
| EPUB | `cfi:epubcfi(...)`, um EPUB CFI | |
| PDF | `page:42` | 1 |
| CBZ, CBR | `page:17` | 0 |

```sh Salve o progresso no livro 1
curl -i -X PUT localhost:8000/library/books/1/progress \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
       "percent": 0.42}'
```

```text 204 No Content
(no body)
```

Leia de volta:

```sh Onde eu estava?
curl localhost:8000/library/books/1/progress \
  -H "Authorization: Bearer $TOKEN"
```

```json 200 OK
{
  "book_id": 1,
  "locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
  "percent": 0.42,
  "finished": false,
  "updated_at": "2026-12-27T14:16:08.810579Z"
}
```

`404` significa que ainda não há nenhum. Abra o livro no começo. `DELETE` no mesmo endereço o marca como não lido.

O servidor não interpreta o CFI. Use um que o seu renderizador de EPUB consiga abrir, e saiba que outro cliente também precisa conseguir.

## Terminado

A partir de 0.99 o livro conta como terminado, porque ninguém vira as últimas páginas de notas. Você também pode enviar `"finished": true`.

`percent` é obrigatório. Deixá-lo de fora é um erro, não um salto para o começo:

```json 400 Bad Request
{
  "error": "percent is required"
}
```

## Com que frequência salvar

Salve no máximo a cada 5 segundos, e uma vez quando o livro for fechado. O servidor aceita duas gravações por segundo de cada usuário. Mais que isso responde `429`:

```text 429 Too Many Requests
Retry-After: 1

{"error":"too many saves, try again later"}
```

A última gravação vence, também entre aparelhos. Não há mesclagem. Por isso, não salve uma posição antes de ler a que está guardada, ou um aparelho que acabou de ser aberto manda o leitor de volta para a página um.

## Continuar lendo

`GET /me/reading` lista os livros em andamento, do lido mais recentemente para o mais antigo, cada um com um pequeno resumo e o link da capa. `?status=finished` lista os terminados.

## Marcadores

Um marcador é um lugar com uma `note` e uma `quote` opcionais.

```sh Marque um lugar
curl localhost:8000/library/books/1/bookmarks \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
       "percent": 0.42,
       "quote": "It is a truth universally acknowledged",
       "note": "The first ball"}'
```

```json 201 Created
{
  "id": 1,
  "book_id": 1,
  "locator": "cfi:epubcfi(/6/2!/4/2/1:0)",
  "percent": 0.42,
  "quote": "It is a truth universally acknowledged",
  "note": "The first ball",
  ...
}
```

`GET` no mesmo endereço os lista, em ordem de `percent`.

Para mudar um, faça `PUT` em `/library/books/1/bookmarks/1`. `note` é obrigatória, e uma `quote` que você deixa de fora permanece. O lugar não pode mudar: apague o marcador e crie outro.

```sh Mude a nota
curl -X PUT localhost:8000/library/books/1/bookmarks/1 \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"note": "Read this again"}'
```

O limite é de 1.000 marcadores para cada usuário em um livro. Passando disso, você recebe `422`. Veja [marcadores](../../../../docs/reference/library.md#bookmarks).
