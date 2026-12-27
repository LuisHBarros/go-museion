# Como tudo se encaixa

Um passeio do `main()` até uma consulta SQL. Depois dele você sabe qual pasta abrir para cada mudança e quais imports o build recusa.

## Um binário, um lugar para as ligações

O servidor é um único programa em Go. O [`main.go`](../../../../main.go) é o único arquivo que conhece todos os módulos. Abra-o e encontre duas funções.

- `run` carrega a configuração, abre o banco de dados, confere as migrações, inicia o servidor HTTP e as tarefas em segundo plano, e depois para tudo.
- `newApp` constrói cada serviço, entrega uns aos outros, registra todas as rotas e devolve o handler e `runJobs`.

Leia `newApp` de cima a baixo uma vez. É comprida, e é o mapa. Os testes do pacote raiz também a chamam, então o que eles testam é o que roda.

## Módulos

O código é dividido dentro de `internal/modules`:

| Pasta | O que é dela |
|---|---|
| `auth` | usuários, sessões, papéis, links assinados, o log de auditoria |
| `library` | livros, autores, gêneros, editoras, séries |
| `ingest` | transformar um arquivo em um livro, com a capa |
| `collections` | coleções e favoritos |
| `reading` | progresso e marcadores |
| `settings` | o que o proprietário muda em tempo de execução, e a movimentação de arquivos entre backends |

Um módulo só pode importar outro pelo pacote `api` dele, inclusive nos testes. `ingest` cria livros por meio de `library/api.Catalog` e nunca importa `library`. Tente do jeito errado e `make lint-modules` aponta o import.

`internal/platform` é o encanamento que qualquer módulo pode usar: `db`, `storage`, `httpjson`, `limit` e outros. Ali não há regras sobre livros ou usuários.

## As guardas são passadas de fora

Nenhum módulo importa `auth` para proteger uma rota. Cada handler tem um método `Routes` que recebe a guarda como argumento, e `newApp` a escolhe:

```go main.go
libraryHandler.Routes(mux, authHandler.RequireLibrary, requireSudo)
```

A primeira guarda envolve as leituras, a segunda, as escritas. `requireSudo` é uma pequena closure sobre `authHandler.RequireRole`. Quando um handler precisa saber quem está pedindo, ele chama `PrincipalFrom`, de `auth/api`.

Assim, um teste dentro de um módulo pode usar uma guarda substituta. Isso também significa que esse teste não sabe dizer se o `main.go` escolheu a guarda certa. Quem faz isso é `TestEveryRouteIsGuarded`, no pacote raiz.

## Camadas dentro de um módulo

| Arquivo | Trabalho |
|---|---|
| `handler.go` | ler a requisição, chamar o serviço, transformar erros em códigos de status |
| `service.go` | regras e transações |
| `repository.go` | SQL |
| arquivos de entidade | construtores que validam, como `NewProgress` |

O módulo `library` foge um pouco disso. Um único `Repository` genérico atende os cinco recursos, e `table.go` descreve as tabelas deles.

## Por onde passa uma requisição

Pegue `GET /library/books/5`.

1. `accesslog.Middleware` dá a ela um id de requisição e a registra no log no fim.
2. `cors.Middleware` responde aos navegadores de outras origens, se houver alguma configurada.
3. O `http.ServeMux` encontra o padrão correspondente.
4. `RequireLibrary` confere o token ou o cookie e permite que a resposta leve links assinados.
5. O método `get` de `resource`, em `library/handler.go`, chama o catálogo.
6. O repositório executa a consulta, e `httpjson.Write` envia a resposta.

## O que roda ao lado das requisições

`runJobs` inicia quatro tarefas: o gerador de capas, a limpeza de sessões, o buscador de pastas e a tarefa das configurações que limpa e move arquivos. Elas param quando o servidor para.

Para ver a árvore completa do projeto e o desenho das dependências, veja [Arquitetura](../../../../docs/reference/architecture.md). Em seguida, acompanhe [um envio](upload.md) por essas camadas.
