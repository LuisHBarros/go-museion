# A vida de um envio

Acompanhe um EPUB da requisição HTTP até virar um livro com capa. Cada passo diz o nome da sua função, para você ler o código junto.

## A requisição

`POST /library/books/upload` é registrada em `ingest/upload.go`, atrás de `requireSudo`. `Handler.upload` faz três coisas antes de ler um arquivo.

1. Pega uma vaga em `Uploads`, um `limit.Limiter`. Sem vaga, sem envio: `503`.
2. Limita o corpo inteiro com `http.MaxBytesReader`.
3. Lê o formulário multipart parte por parte, então um arquivo grande nunca fica todo na memória. `extendDeadlines` dá dez minutos a cada parte, bem mais que o timeout normal do servidor.

Para cada parte `file`, `upload.addFile` chama `Service.Ingest`, em `ingest/service.go`.

## Arquivo temporário, hash, formato

`Ingest` primeiro reserva espaço em disco com `Disk.Reserve`, o dobro do tamanho quando o backend ativo é o disco local. Depois cria `ingest-*` em `DATA_DIR/tmp`.

`Service.receive` copia a parte para ele por um `io.MultiWriter`, que calcula o SHA-256 pelo caminho. Um arquivo acima do limite devolve `ErrTooLarge`.

Os primeiros 512 bytes vão para `detect`, em `ingest/detect.go`. Um EPUB é um zip cuja primeira entrada diz `application/epub+zip`. A extensão só decide quando os bytes não conseguem.

## Olhar antes de guardar

`Service.add` trava a chave de armazenamento, `books/ab/cd/<sha256>.epub`, pelo resto da importação. Sem a trava, uma importação que falhasse poderia apagar o arquivo que um segundo envio do mesmo livro acabou de guardar.

Com a trava:

- `checkNew` pergunta ao catálogo pelo hash. Se ele já existe, o resultado é um `DuplicateError` com o id do livro antigo.
- `checkRoom` compara o tamanho da biblioteca com o limite dela.
- `parse` roda `metadata.EPUB{}.Parse`. O arquivo veio de um estranho, então um panic é recuperado. Metadados ilegíveis não são um erro.
- `buildDraft`, em `ingest/draft.go`, limpa os valores e preenche as lacunas a partir do nome do arquivo.

## Primeiro o arquivo, depois o livro

`storeAndImport` chama `Put` no backend ativo e depois `ImportBook`, em `library/import.go`. A ordem é de propósito. Um arquivo sem livro é inofensivo. Um livro sem o seu arquivo está quebrado.

`ImportBook` roda uma transação, em `bookImport.run`:

1. confere os gêneros;
2. encontra ou cria, pelo slug, os autores, a editora e a série;
3. insere o livro, o que também grava os vínculos e o texto de busca;
4. insere uma linha em `cover_jobs` com `addCoverJob`, se o arquivo tem capa.

Duas importações podem disputar a criação do mesmo autor. A que perde recebe `errLostRace`, e a transação inteira roda de novo, até cinco vezes. Se a importação falhar de vez, `storeAndImport` apaga o arquivo novo, mas só quando nenhum livro pode estar usando-o.

Se der certo, `Service.add` chama `covers.Wake()`, e o handler registra o resultado do arquivo.

## A capa, depois

A resposta não espera pela capa. O `CoverWorker`, em `ingest/covers.go`, faz uma de cada vez, porque decodificar uma imagem grande gasta muita memória.

1. `runDue` pede a `NextCoverJob` a tarefa mais antiga que já venceu.
2. `runJob` salva a tentativa **antes** de começar. Uma imagem que derruba o servidor não volta logo para o começo da fila.
3. `readCover` abre o arquivo guardado e o analisa de novo.
4. `decodeCover` confere as dimensões antes de decodificar.
5. `scaleCover` gera uma imagem de 600 e outra de 300 pixels de largura, salvas em JPEG.
6. `SetCover` grava a chave no livro e apaga a tarefa.

Um erro de armazenamento é tentado de novo mais tarde. Uma imagem quebrada faz o gerador desistir na hora. Como a fila é uma tabela, reiniciar não perde nada.

A busca em uma pasta entra no mesmo caminho em `Service.Ingest`. Ela fica em `ingest/scanner.go`.
