# Erros e limites

Um formato só para os erros, uma tabela curta sobre o que fazer com cada código e como dar nome a uma requisição para o proprietário achá-la no log.

## O formato

Um erro tem um código de status e, quase sempre, este corpo:

```json 404 Not Found
{
  "error": "book not found"
}
```

Decida pelo código de status. O texto é para pessoas e pode mudar.

A exceção é um endereço ou método que não existe. Ele responde `404` ou `405` em texto puro. Não espere JSON de todo erro: um proxy no meio do caminho tem os dele.

## Os códigos

| Código | Significa | Seu cliente deve |
|---|---|---|
| `400` | a requisição está errada | corrigir, sem repetir |
| `401` | sem token, ou ele morreu | entrar de novo |
| `403` | você não pode, ou falta `X-Museion-Client` | não repetir |
| `404` | não existe, ou é de outra pessoa | tirar da sua lista |
| `409` | há um conflito: nome já usado, ainda em uso, já em andamento | avisar o usuário |
| `413` | grande demais | enviar menos |
| `415` | arquivo não suportado | pular o arquivo |
| `422` | você atingiu um limite | avisar o usuário |
| `429` | rápido demais, ou logins falhos demais | esperar o `Retry-After` |
| `500` | o servidor falhou | tentar mais tarde, informar o problema |
| `503` | ocupado, ou parando | esperar, respeitar o `Retry-After` se houver |
| `507` | disco ou biblioteca cheios | parar de enviar |

Uma armadilha: `POST /auth/password` responde `401` quando a **senha atual** está errada. Sua sessão está em ordem, então não desconecte o usuário.

## Corpos rigorosos

Um corpo JSON tem no máximo 1 MiB. Um campo que a rota não conhece é recusado, então um erro de digitação não passa em silêncio:

```sh Um campo escrito errado
curl -X PUT localhost:8000/library/books/1 \
  -H "Authorization: Bearer $TOKEN" \
  -d '{"titel": "x"}'
```

```json 400 Bad Request
{
  "error": "invalid JSON body"
}
```

E lembre que um `PUT` em um livro, autor, gênero, editora ou série o substitui: um campo que você deixa de fora é apagado.

## Esperar

Repita um `429` ou um `503` depois do número de segundos em `Retry-After` e desista depois de algumas tentativas. Repita `GET` à vontade. Antes de repetir um `POST`, confira se o primeiro não funcionou. Um envio pode ser repetido sem risco: na segunda vez ele responde `duplicate`.

O servidor tem 10 segundos para responder à maioria das requisições. Envios, arquivos de livros e buscas em pastas têm mais tempo.

## Ids de requisição

Toda resposta tem um cabeçalho `X-Request-ID`, e o log do servidor tem o mesmo valor. Coloque-o nos seus relatos de bug.

Você mesmo pode escolhê-lo, com até 64 letras, dígitos e `-`:

```sh Dê um nome à requisição
curl -i localhost:8000/auth/me \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-Request-ID: my-app-42"
```

```text 200 OK
X-Request-Id: my-app-42
```

A linha do log então termina com `request_id=my-app-42`.

## Limites que vale conhecer

| O quê | Limite |
|---|---|
| `limit` em uma lista | 200 |
| gravações de progresso | 2 por segundo |
| coleções por usuário | 500 |
| livros em uma coleção | 10.000 |
| marcadores por livro | 1.000 |

A lista completa de rotas, com os erros de cada uma, está em [Rotas](../../../../docs/reference/routes.md). Todos os campos estão em `/openapi.yaml`, que o seu próprio servidor entrega a quem pedir.
