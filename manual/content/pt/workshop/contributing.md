# Enviar uma mudança

O que rodar antes do push, o que o CI vai rodar depois e como ensinar ao linter um erro que você não quer ver duas vezes.

Este repositório ainda não tem um guia de contribuição nem um arquivo de licença. Esta página descreve apenas o que as verificações dele exigem.

## Trabalhe em uma branch

O CI roda em todo pull request, nos pushes para `master`, em tags de versão e à noite. Um push para `master` também publica a imagem `edge`, então mantenha seu trabalho em uma branch até ele ser revisado.

## Verifique antes do push

```sh
make tidy-check
make lint
make cover-check
make web-check
make manual manual-check
```

`tidy-check` falha se `go.mod` ou `go.sum` mudarem com `go mod tidy`. `lint` deve terminar com `0 issues.` Se ele disser `golangci-lint not installed, skipped`, você não rodou o lint. [A oficina](index.md#traps) mostra como instalar. A última linha gera este manual e encontra links quebrados e rotas que não existem.

`make lint` é mais que um linter. Ele também verifica:

- os limites entre módulos (`scripts/check-modules.sh`);
- se a árvore do projeto na página de arquitetura lista todos os pacotes;
- os arquivos compose, o Dockerfile e as actions com versão fixada;
- código morto e vulnerabilidades conhecidas.

## O que o CI acrescenta

Além dos seus comandos, ele roda os testes de navegador, os testes em PostgreSQL e MySQL, as regras de alerta do Prometheus e os testes de S3. Ele constrói a imagem para `amd64` e `arm64` e a inicia com cada banco de dados. Está tudo em [`ci.yml`](../../../../.github/workflows/ci.yml).

## O que um bom pull request tem

- Uma mudança, com os testes dela.
- Tudo o que [precisa mudar junto](../../../../docs/reference/development.md#changing-the-code): uma rota e sua especificação, uma variável e o `.env.example`, um pacote novo e a árvore do projeto.
- Uma nova dependência direta incluída na lista `depguard` do `.golangci.yml`. Sem isso, o lint falha. Antes, pergunte a si mesmo se você precisa dela.
- Documentação que diz o que o código faz agora.

## As regras de lint do projeto

O [`lint/rules.go`](../../../../lint/rules.go) tem regras que nenhum linter pronto tem. Cada uma vem com um comentário que diz o porquê. Algumas delas:

| Regra | Exige |
|---|---|
| `constantSQL` | consultas constantes, com os valores ligados a `?` |
| `savedTime` | `db.Now()` nos módulos |
| `limitWithoutLock` | um limite contado por um método `...ForUpdate` |
| `noModTime` | arquivos servidos sem a data de modificação |
| `noURLInLogs` | nada de query strings nos logs, elas carregam assinaturas de links |

## Acrescente uma regra

Quando uma revisão encontrar um bug de verdade, tente pegar a família inteira dele. Uma regra é uma função que recebe um `dsl.Matcher`:

```go
func savedTime(m dsl.Matcher) {
	m.Import("time")

	m.Match(`time.Now().UTC()`).
		Where(m.File().PkgPath.Matches(`/internal/modules/`) && !m.File().Name.Matches(`_test\.go$`)).
		Report(`use db.Now(), which has the precision that the databases keep`)
}
```

Escreva o comentário acima dela, incluindo o que ela não enxerga. Depois limpe o cache, ou você vai ler resultados antigos:

```sh
golangci-lint cache clean
make lint
```

Quebre a regra de propósito uma vez e veja ela reclamar. Uma regra que nunca disparou talvez nunca dispare. Se um padrão não consegue expressar o erro, escreva um teste ou um script em `scripts/`.

## Traduza um capítulo

O manual existe em inglês, português e espanhol. Uma tradução é um arquivo com o mesmo nome na pasta do seu idioma, como `manual/content/pt/manual/install.md`. Sem ele, o site mostra o capítulo em inglês e avisa. A referência existe só em inglês.

`make manual` compara cada tradução com o capítulo em inglês. O código, as seções, as imagens e os endereços dos links precisam ser os mesmos, para que um comando não esteja certo em um idioma e desatualizado em outro. Quando você mudar uma dessas coisas em inglês, mude também nos outros idiomas.

Use as palavras que o app mostra. Elas estão em `web/src/messages.ts`.
