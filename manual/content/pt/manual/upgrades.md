# Atualizar

Saiu uma versão nova. Faça backup, instale, veja se está tudo bem. Se não estiver, dá para voltar.

Antes, leia as notas da [release](https://github.com/LuisHBarros/go-museion/releases) e das que você pulou. Só a release mais recente recebe correções.

## Faça backup

Sempre, e antes de tudo. Veja [Backup e restauração](backup.md).

## Com o instalador

Foi o `museion install` que montou a sua biblioteca? Então o programa dele também a atualiza. Na máquina do servidor, baixe o da release nova e execute. Em arm64, troque o valor de `bin` por `museion-linux-arm64`:

```sh
url=https://github.com/LuisHBarros/go-museion/releases/latest/download
bin=museion-linux-amd64
curl -fLO $url/$bin -fLO $url/SHA256SUMS &&
  sha256sum -c --ignore-missing SHA256SUMS &&
  chmod +x $bin &&
  ./$bin update
```

Ele pergunta qual é a pasta e não muda nada até você confirmar. Depois copia o banco para `update-backups`, nessa pasta, e inicia a versão nova. Ele não copia os livros, nem um banco que está em um servidor seu.

Se ele parar no meio, execute de novo. Os detalhes estão em [Upgrades](../../../../docs/reference/deployment.md#with-museion-update).

## Baixe e inicie

Isto é para uma biblioteca que você montou à mão. Na pasta do `compose.yaml`:

```sh
docker compose pull && docker compose up -d
```

Com PostgreSQL ou MySQL, os dois comandos precisam dos dois arquivos do compose. O Docker baixa a versão nova, atualiza o banco e só então inicia o servidor.

## Confira

```sh
docker compose ps
curl localhost:8000/health/db
```

O servidor aparece como em execução e, depois de meio minuto, saudável. O segundo comando diz `OK`. Então abra um livro. Se algo falhar, `docker compose logs migrate server` diz o motivo.

## Fixe uma versão

Sem uma escolha, você recebe `latest`. É bom para experimentar, e surpreendente em uma biblioteca de que você cuida. Coloque no `.env` a versão exata que quer, tirada da release:

```sh
MUSEION_VERSION=1.4.2
```

Uma versão completa nunca muda. Para atualizar, troque o número, depois baixe e inicie. O instalador fixa a versão para você, e o `museion update` a troca. Uma curta, como `1.4`, acompanha as correções dela. Antes da 1.0, uma versão menor nova pode quebrar programas que usam a API.

## Volte atrás

Depois do `museion update`, coloque de volta a cópia que ele fez: [estes passos](../../../../docs/reference/deployment.md#go-back-with-the-backup-of-an-update) têm todos os comandos.

Depois de uma atualização à mão, o jeito mais seguro é [restaurar](../../../../docs/reference/backup.md#restore) o backup de antes dela, com a `MUSEION_VERSION` antiga. Dos dois jeitos, você perde o que aconteceu desde então.

O outro jeito desfaz as mudanças de banco da versão nova e exclui o que elas acrescentaram. Tem que ser feito **antes** de você mudar a `MUSEION_VERSION`, porque só a versão nova sabe como fazer. Siga [Upgrades](../../../../docs/reference/deployment.md#upgrades) à risca.

Com MySQL, uma atualização que para no meio não pode ser desfeita: restaure o backup.
