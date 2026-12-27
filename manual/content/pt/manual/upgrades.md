# Atualizar

Saiu uma versão nova. Faça backup, baixe, veja se está tudo bem. Se não estiver, dá para voltar.

Antes, leia as notas da [release](https://github.com/LuisHBarros/go-museion/releases) e das que você pulou. Só a release mais recente recebe correções.

## Faça backup

Sempre, e antes de tudo. Veja [Backup e restauração](backup.md).

## Baixe e inicie

Na pasta do `compose.yaml`:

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

Uma versão completa nunca muda. Para atualizar, troque o número, depois baixe e inicie. Uma curta, como `1.4`, acompanha as correções dela. Antes da 1.0, uma versão menor nova pode quebrar programas que usam a API.

## Volte atrás

O jeito mais seguro é [restaurar](../../../../docs/reference/backup.md#restore) o backup de antes da atualização, com a `MUSEION_VERSION` antiga. Você perde o que aconteceu desde então.

O outro jeito desfaz as mudanças de banco da versão nova e exclui o que elas acrescentaram. Tem que ser feito **antes** de você mudar a `MUSEION_VERSION`, porque só a versão nova sabe como fazer. Siga [Upgrades](../../../../docs/reference/deployment.md#upgrades) à risca.

Com MySQL, uma atualização que para no meio não pode ser desfeita: restaure o backup.
