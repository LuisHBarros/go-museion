# Solução de problemas

Encontre seu sintoma. Se não estiver aqui, pergunte aos logs: `docker compose logs migrate server`.

## Não dá para entrar pelo celular

**Causa.** O endereço não é HTTPS. Com a porta fechada, como vem, o celular nem alcança a biblioteca. Com ela aberta em `http://`, a resposta ao entrar é que precisa de HTTPS. Um certificado em que o celular não confia também falha.

**Solução.** Siga [HTTPS e celulares](https.md).

## Muitas tentativas de acesso

**Causa.** Cinco senhas erradas para um nome em 15 minutos, a não ser que você tenha mudado esses números. Agora até a certa precisa esperar. Se todos ficam bloqueados ao mesmo tempo, seu proxy reverso provavelmente não está em `TRUSTED_PROXIES`.

**Solução.** Espere, ou rode `docker compose restart server`, que esquece as contagens. Depois [indique o proxy](https.md#name-the-proxy).

## Envio recusado: servidor ocupado

**Causa.** Já há dois envios em andamento, talvez em outra aba ou de outra pessoa. O servidor responde com o status 503.

**Solução.** Espere e aperte *Tentar novamente*. Para permitir mais, aumente `UPLOAD_MAX_CONCURRENT` no `.env` e rode `docker compose up -d`.

## Falta disco ou a biblioteca está cheia

**Causa.** Os dois são o status 507. O Museion mantém 1024 MB do disco livres, e um livro precisa do dobro do próprio tamanho enquanto é adicionado. *the library is full* quer dizer que `LIBRARY_MAX_GB` foi atingido.

**Solução.** Libere espaço, aumente o limite ou [mova os livros para o S3](storage.md). Mudanças no `.env` pedem `docker compose up -d`.

## Um livro não tem capa

**Causa.** O arquivo não tem, a imagem está quebrada, ou o servidor desistiu depois das falhas. Ou só não ficou pronta ainda.

**Solução.** Veja [Um livro sem capa](details.md#a-book-without-a-cover).

## A busca não encontra nada

**Causa e solução**, conforme o que a contagem diz:

- *0 adicionados, 0 já na biblioteca, 0 com erro*: `LIBRARY_PATHS` está vazio, ou a pasta não tem arquivos EPUB, PDF, CBZ ou CBR. Arquivos ocultos e links são ignorados.
- Arquivos *com erro*: o caminho está errado ou não foi montado, ou o servidor não pode lê-lo. O log diz qual.
- *já na biblioteca*: os livros estão na biblioteca. Tudo certo.

Confira [a configuração da pasta](folders.md#show-museion-the-folder), com a linha do `:ro` e o mesmo caminho dos dois lados.

## O servidor não inicia depois de atualizar

**Causa.** `docker compose logs migrate server` conta. *Migrations behind* quer dizer que o banco não foi atualizado. *A migration which this version does not know* quer dizer que você voltou para uma versão mais antiga. *Did not finish* quer dizer que uma atualização do MySQL quebrou no meio.

**Solução.** No primeiro caso, `docker compose up -d` roda a atualização. No segundo, volte para a versão mais nova e [volte atrás do jeito certo](upgrades.md#go-back). No terceiro, [restaure o backup](backup.md#restore).

## O S3 não está em uso

**Causa.** A página de configurações diz *Em uso local* e mostra o motivo: chaves ausentes, um bucket que não responde, ou região ou endpoint errados.

**Solução.** Corrija a causa, rode `docker compose up -d` se mudou o `.env` e aperte *Salvar armazenamento* com *S3* escolhido. Os livros adicionados nesse meio-tempo estão no disco; [mova-os](storage.md#move-the-books).

## Você esqueceu a senha do único proprietário

Não há comando nem e-mail de redefinição. O que dá para fazer, do melhor para o pior:

1. **Existe outro Proprietário.** Ele aperta *Redefinir senha* em *pessoas*.
2. **Você ainda está conectado em algum lugar.** Adicione um segundo Proprietário em *pessoas*, entre com ele e redefina a sua.
3. **Nenhum dos dois.** Você precisa editar o banco de dados à mão. Isso não é um recurso com suporte.

Para o terceiro, você precisa de uma conta cuja senha você saiba. Com SQLite, [faça backup](backup.md) primeiro e então torne essa conta Proprietário, com o nome de usuário dela no lugar de `reader`:

```sh
docker compose stop server
docker run --rm --volumes-from "$(docker compose ps -aq server)" alpine sh -c \
  "apk add --no-cache sqlite && sqlite3 /data/museion.db \"UPDATE users SET role='sudo' WHERE username='reader'\""
docker compose start server
```

Entre com essa conta e redefina a senha esquecida em *pessoas*.

Não há nenhuma outra conta? No mesmo lugar, rode antes `UPDATE server_options SET registration_mode='open'`, inicie o servidor, cadastre-se, depois pare-o e promova a conta nova. Feche o cadastro em seguida.

Com PostgreSQL ou MySQL, os mesmos comandos passam pelo `psql` ou `mysql` no contêiner `db`.
