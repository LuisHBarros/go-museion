# PostgreSQL ou MySQL

O Museion guarda o catálogo em SQLite, um único arquivo que não pede cuidados. Ele também pode usar PostgreSQL ou MySQL. Escolha antes de adicionar livros.

## Fique com o SQLite

Para uma casa ou um grupo pequeno, o SQLite é a resposta certa. Ele já está lá, não tem senha nem um segundo servidor, e o backup é um arquivo compactado só.

Escolha outro banco se você já administra sua biblioteca assim, ou se tem um motivo de verdade, e não a impressão de que maior é melhor.

## Use PostgreSQL

Baixe o `compose.postgres.yaml` da [última release](https://github.com/LuisHBarros/go-museion/releases/latest) para a pasta do `compose.yaml`. Escolha uma senha e coloque-a no `.env`:

```sh
DB_PASSWORD=choose-a-long-one
```

Inicie com os dois arquivos:

```sh
docker compose -f compose.yaml -f compose.postgres.yaml up -d
```

O Docker inicia o banco, o prepara e então inicia o Museion. `docker compose -f compose.yaml -f compose.postgres.yaml ps` mostra `db` e `server` como saudáveis.

Para MySQL, faça o mesmo com `compose.mysql.yaml`.

De agora em diante, passe os dois arquivos para **todo** comando. Esqueça o segundo em um `up`, e o servidor inicia com SQLite, com uma biblioteca que parece vazia. Nada se perdeu: rode de novo com os dois arquivos. Se você também tem um `compose.override.yaml`, acrescente-o com mais um `-f`.

## Nada se move sozinho

Não há ferramenta que copie uma biblioteca de um banco para outro. Um banco novo começa vazio: sem livros, sem contas, sem progresso. Você criaria o proprietário de novo e adicionaria os arquivos de novo, e todos perderiam a posição de leitura.

Os arquivos antigos ficam no volume de dados, sem ninguém que os use. Não force uma limpeza enquanto ainda puder voltar atrás.

Então decida no primeiro dia. Há mais sobre as configurações em [Deployment](../../../../docs/reference/deployment.md#compose), e os backups também mudam: veja [Backup e restauração](backup.md).
