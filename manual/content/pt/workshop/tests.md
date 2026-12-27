# Testes

Onde os testes estão, como rodá-los nos três bancos de dados e o que o CI não deixa passar.

## Rode o que precisar

```sh
go test ./internal/modules/reading -run TestBookmarkLimitRace -race
go test . -run TestEveryRouteIsGuarded
make cover-check
```

O primeiro roda um teste de um módulo. O segundo roda um teste do app inteiro. O terceiro roda tudo com o detector de condições de corrida e termina com uma linha `total coverage:`.

## Onde eles ficam

- **Testes de módulo** ficam ao lado do código, em `internal/modules/X`. Eles montam um só módulo, com um substituto para o login.
- **Testes do app** são os arquivos `*_test.go` da raiz. `newTestServer`, em `main_test.go`, chama a `newApp` de verdade, então as guardas e as ligações são as que vão para produção.
- **Testes de navegador** ficam em `web/e2e`. Os testes unitários do app web ficam em `web/src`.

Dois auxiliares fazem boa parte do trabalho.

`dbtest.Open`, em `internal/platform/db/dbtest`, dá a cada teste um banco de dados vazio e já migrado e o descarta depois. Use-o em todo teste novo que precise de um.

`apitest.Serve`, em `internal/platform/apitest`, envia uma requisição a um handler e compara a requisição e a resposta com o `api/openapi.yaml`. Um status ou um campo que o arquivo não descreve faz o teste falhar.

## No PostgreSQL ou no MySQL

Os testes usam SQLite, a menos que `TEST_DB_DRIVER` diga outra coisa. Inicie um servidor descartável com Docker e informe-o nas variáveis. Os comandos estão em [PostgreSQL e MySQL](../../../../docs/reference/development.md#postgresql-and-mysql). Cada teste cria um banco de dados ali e o apaga, então nunca os aponte para um servidor que guarde algo que você queira manter.

Fique de olho na saída. Um teste que foi pulado não prova nada.

## Testes cujo nome termina em Dialect

Algumas coisas não existem no SQLite, como a trava que faz duas migrações esperarem uma pela outra. Esses testes chamam `dbtest.NotSQLite`, e o nome deles termina em `Dialect`. Com as variáveis do servidor definidas, este script os roda e falha se algum foi pulado ou se nenhum rodou:

```sh
scripts/check-dialect-tests.sh
```

A direção contrária é `dbtest.SQLiteOnly`, para o que diz respeito ao próprio SQLite.

Os testes de S3 funcionam do mesmo jeito: são pulados sem `TEST_S3_ENDPOINT`. Veja [S3](../../../../docs/reference/development.md#s3).

## Cobertura

`make cover-check` exige pelo menos 65% de todas as instruções **e** pelo menos 50% de cada função. O segundo limite é o que você vai encontrar. Uma função nova com um caminho de erro sem teste pode quebrar o build mesmo com o total em ordem. A saída diz o nome da função.

## Testes de navegador

```sh
make web build
cd web
npx playwright install --with-deps
npx playwright test
```

Eles iniciam o binário gerado, com um banco SQLite temporário, atrás de um proxy HTTPS, e rodam no Chromium, no Firefox e no WebKit. Faça o build antes: eles testam `bin/museion`, não o seu código-fonte.

## Testes de carga

```sh
make loadtest
```

Eles têm a build tag `loadtest`, então as execuções normais não os enxergam. Um deles envia 20 arquivos ao mesmo tempo e verifica o pico de memória do servidor. No CI, eles rodam à noite e quando o workflow é iniciado à mão.

A seguir: [mudar uma rota](routes.md), onde a maioria desses testes se manifesta.
