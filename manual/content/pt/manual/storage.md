# Livros no S3

Os livros moram no disco da máquina, e tudo bem. Aqui você descobre quando o S3 vale a pena e como levar seus livros para lá e trazê-los de volta.

## Vale a pena?

O S3 é um jeito de guardar arquivos em um *bucket* de um serviço de armazenamento. Ele ajuda quando o disco da máquina é pequeno demais, ou quando o serviço guarda os arquivos com mais segurança que esse disco. Custa dinheiro ou mais um programa para cuidar, mais uma senha e uma segunda coisa para fazer backup. Se os livros cabem no disco, fique nele.

O serviço pode ser a AWS ou qualquer coisa que fale S3. O RustFS é um exemplo que você pode rodar por conta própria. O banco de dados fica onde está, e o servidor ainda precisa de algum espaço livre no disco para os envios.

## Dê as chaves ao servidor

Crie um bucket e uma chave que possa ler e escrever nele. Coloque a chave no `.env`:

```sh
AWS_ACCESS_KEY_ID=your-key-id
AWS_SECRET_ACCESS_KEY=your-secret
```

Rode `docker compose up -d`. As chaves ficam no ambiente: nunca vão para o banco de dados nem para o aplicativo.

## Aponte para o bucket

Abra *Gerenciar biblioteca*, depois *configurações*, e procure **Armazenamento**.

![A parte de armazenamento da página de configurações, com campos para bucket, região, endpoint e prefixo, e botões para mover livros](../../../shots/storage.light.jpg "Para onde vão os livros novos.")

Preencha **S3 bucket**. Na AWS, preencha **S3 região**. Em outro serviço, preencha **S3 endpoint**, o endereço web dele visto de dentro do contêiner, onde `localhost` é o próprio contêiner. Muitos desses serviços também precisam de *Usar URLs no estilo de caminho*. **S3 prefixo** é uma pasta opcional dentro do bucket.

Em **Armazenar novos livros em**, escolha *S3* e aperte *Salvar armazenamento*. O servidor grava um pequeno arquivo de teste e o remove. Você vê *Salvo* e *Em uso s3*. Se falhar, você vê o motivo, e nada muda.

## Mova os livros

Agora os livros novos vão para o bucket. Os antigos continuam no disco e ainda abrem. Para movê-los, aperte *Mover para s3* em **Movendo livros** e confirme. Recarregue a página para ver a contagem. Cada arquivo é copiado e conferido antes de o original ser excluído.

A volta é igual: escolha *Armazenamento local*, *Salvar armazenamento*, depois *Mover para local*. Antes, confira se o disco tem espaço.

Um livro que falha fica onde estava. Comece a movimentação de novo para tentar outra vez. Enquanto houver livros no S3, o bucket, o endpoint e o prefixo não podem mudar.

## Arquivos sem uso

Uma queda ou uma movimentação interrompida pode deixar arquivos que nenhum livro usa. *Procurar arquivos sem uso* os conta. Recarregue e, se houver algum, *Excluir arquivos sem uso* os remove.

Essa função confia no banco de dados. Nunca exclua depois de [restaurar um backup antigo](backup.md) antes de entender o que seria apagado, e nunca deixe duas bibliotecas dividirem um bucket e um prefixo.

Os detalhes estão em [Storage](../../../../docs/reference/storage.md#s3).
