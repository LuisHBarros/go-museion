# Montar a oficina

Você clonou o repositório e sabe um pouco de Go. No fim deste capítulo, o servidor e o app web estão rodando, você tem uma conta própria e todas as verificações passam na sua máquina.

## O que instalar

- **Go**, na versão indicada na linha `go` do [`go.mod`](../../../../go.mod). Hoje é a 1.27.5.
- **Node 26**, com npm, para o app web.
- **make** e um **compilador C** como o `gcc`. Os testes rodam com o detector de condições de corrida, que precisa de um.
- **golangci-lint**, para o lint completo. Veja [as armadilhas](#traps) mais abaixo.

Se você usa o [mise](https://mise.jdx.dev), `mise install` lê o [`mise.toml`](../../../../mise.toml) e instala o Go e o Node para você. Você não precisa de Docker nem de um servidor de banco de dados: o desenvolvimento usa SQLite.

## Rodar a API

Rode estes comandos na raiz do repositório:

```sh
cp .env.example .env
make migrate-up
```

O último comando imprime uma linha `applied` para cada migração, a partir de `applied 0001_auth`, e termina assim:

```text Você deve ver
sqlite: 19 migration(s) applied
```

O número cresce junto com o projeto. Agora inicie o servidor:

```sh
make start
```

Ele registra no log um aviso com um `setup_token` e depois `msg="Starting server" addr=[::]:8000`. Deixe-o rodando. Em um segundo terminal, pergunte se ele está bem:

```sh
curl localhost:8000/health/db
```

Ele responde `OK`.

## Rodar o app web ao lado

Nesse segundo terminal:

```sh
cd web
npm ci
npm run dev
```

O Vite avisa que está pronto e mostra um endereço `Local:`, normalmente `http://localhost:5173/`. Ele serve o app web e repassa as requisições da API para a porta 8000. Mudanças em `web/src` aparecem na hora. Depois de uma mudança em Go, pare o `make start` e rode-o de novo.

Da próxima vez, basta `make web-dev` na raiz.

## Criar a primeira conta

Abra o endereço `Local:`. A página inicial diz *Esta biblioteca é nova e ainda não tem contas*. Clique em **Configurar esta biblioteca**.

Copie o valor depois de `setup_token=` no terminal do servidor para o campo **Token de configuração**. Preencha um nome de usuário, um e-mail e uma senha. A senha precisa de pelo menos seis caracteres, com uma letra, um dígito e um símbolo.

Clique em **Criar primeira conta**. Você entrou, e a página diz *Suas estantes estão vazias*. Essa conta é a `sudo`: ela pode fazer tudo.

Perdeu o token? Reinicie o servidor. Enquanto não existir uma conta, cada início imprime um novo.

## Rodar um teste, depois todas as verificações

Comece com um único teste:

```sh
go test ./internal/modules/auth -run TestLastSudoIsProtected -race -v
```

Entre as linhas de log você vê `--- PASS: TestLastSudoIsProtected`, depois `PASS` e uma linha `ok` para o pacote. Os testes do app inteiro ficam no pacote raiz:

```sh
go test . -run TestEveryRouteIsGuarded -race
```

Ele imprime uma linha que começa com `ok`. Antes de fazer push, rode o que o CI roda para a sua parte do código:

```sh
make lint
make cover-check
make web-check
```

- `make lint` informa `No vulnerabilities found.` e, no fim, `0 issues.` Ele precisa de rede para baixar algumas das suas ferramentas.
- `make cover-check` roda todos os testes e termina com uma linha como `total coverage: 92.7% (minimum 65%)`.
- `make web-check` verifica o app web: tipos, lint, testes, build e limites de tamanho.

O CI também roda [os testes de navegador](../../../../docs/reference/architecture.md#web-app) e os testes em [PostgreSQL e MySQL](../../../../docs/reference/development.md#postgresql-and-mysql).

## Armadilhas

**O lint que não rodou.** Sem o golangci-lint, `make lint` termina com sucesso mesmo assim. Ele só imprime `golangci-lint not installed, skipped`. Instale a versão que o CI usa:

```sh
go -C tools install github.com/golangci/golangci-lint/v2/cmd/golangci-lint
```

Ele vai parar em `$(go env GOPATH)/bin`, que precisa estar no seu `PATH`.

**O binário sem app web.** `make build` sozinho gera um binário só com a API: o `/` dele responde `404`. Faça antes o build do app web:

```sh
make web
make build
```

**Entrar de outro aparelho.** O cookie de sessão exige HTTPS fora do `localhost`. Em HTTP puro, a entrada é recusada com *logging in from a browser needs HTTPS*.

**Outra porta.** O proxy do Vite espera a API na porta 8000. Se você mudar `PORT`, mude também o [`web/vite.config.ts`](../../../../web/vite.config.ts).

## Para onde ir agora

Leia como os [módulos podem conversar entre si](../../../../docs/reference/architecture.md#module-boundaries) antes de escrever código, e [o que precisa mudar junto](../../../../docs/reference/development.md#changing-the-code) antes de abrir um pull request. Todos os alvos estão em [Alvos do make](../../../../docs/reference/development.md#make-targets).
