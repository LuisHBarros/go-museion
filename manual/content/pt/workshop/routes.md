# Mudar uma rota

Uma lista de passos, mostrada em uma rota pequena: `PUT /library/books/{id}/favorite`. Siga os passos em ordem e os testes vão achar o que você esqueceu.

## 1. Handler

Em `collections/favorites_handler.go`. Ele lê a entrada, chama o serviço e responde:

```go
func (h *Handler) addFavorite(w http.ResponseWriter, r *http.Request, userID int64) {
	if bookID, ok := httpjson.PathID(w, r, "id"); ok {
		h.done(w, r, h.svc.AddFavorite(r.Context(), userID, bookID))
	}
}
```

`done` responde `204` ou deixa `fail` transformar o erro em um status. Um erro novo precisa do seu case ali, senão o cliente recebe um `500`.

Para um corpo JSON, use `httpjson.Decode`. Faça de cada campo obrigatório um ponteiro e responda `400` quando ele for nil, para que `{}` não consiga apagar nada.

## 2. Serviço

Em `collections/favorites.go`. Regras e SQL ficam abaixo do handler. Adicionar o mesmo favorito duas vezes dá certo, e um livro que não existe resulta em `ErrBookNotFound`.

## 3. Registre e proteja

Acrescente o padrão ao mapa em `Routes`:

```go
"PUT /library/books/{id}/favorite":        h.addFavorite,
```

O módulo envolve tudo na guarda que recebe, e `newApp` passa `authHandler.RequireLibrary`. Uma rota que só o proprietário pode chamar precisa de `requireSudo`.

## 4. A especificação

O `api/openapi.yaml` é escrito à mão:

```yaml
/library/books/{id}/favorite:
  put:
    operationId: addFavorite
    responses:
      "204": {description: "It is one now, also if it already was."}
      "404": {$ref: "#/components/responses/NotFound"}
```

Liste todos os status que a rota pode responder. `TestSpecificationHasEveryRoute` falha quando falta uma rota, e `TestEveryRouteIsGuarded` lê neste arquivo quem pode chamá-la. Em uma rota do proprietário, o `403` precisa apontar para `Forbidden`, ou o papel não é verificado.

Os tipos do app web saem deste arquivo. Gere-os de novo e faça commit do resultado, ou `make web-check` falha:

```sh
cd web
npm ci --prefix tools
npm run types
```

## 5. As duas tabelas de teste

Em `openapi_test.go`, acrescente uma linha a `TestEveryAnswerIsAsDescribed`:

```go
{"PUT /library/books/1/favorite", 204},
```

Se a rota recebe JSON, acrescente também a `fullBodies`, em `required_test.go`, um corpo com **todos** os campos. `TestRequiredFieldsAreRequired` então omite um campo por vez e compara com a lista `required` da especificação.

## 6. Documentos e Bruno

- Acrescente a rota à tabela dela em [Rotas](../../../../docs/reference/routes.md).
- Acrescente uma requisição em `bruno/`, neste caso `bruno/favorites/Add favorite.bru`.

`make manual-check` falha se a tabela e a especificação discordarem. Nada verifica a requisição do Bruno: o teste é você.

## 7. Log de auditoria

Uma mudança que só o proprietário pode fazer é registrada no log de auditoria, a não ser que o caminho fique sob `/library/`. Chame `Audit`, de `auth/api`, dentro da transação da mudança, como faz `settings`:

```go
return authapi.Audit(ctx, tx, s.dialect, actionSetOptions, strings.Join(changed, ", "))
```

Nunca coloque um segredo no detalhe. `TestEveryAnswerIsAsDescribed` conta as entradas, então uma que falte faz o teste falhar. Um favorito pertence a um único usuário, por isso não tem nenhuma.

## Confira

```sh
go test . ./internal/modules/collections -race
make lint
```

Os dois devem passar antes de você [enviar a mudança](contributing.md).
