# Perguntas

O que as pessoas perguntam na primeira semana, respondido sem cerimônia.

## Que arquivos ele abre?

EPUB, PDF, CBZ e CBR. MOBI e AZW3, não: o envio diz *unsupported format*, e a busca nas pastas passa direto por eles. Converta-os antes com uma ferramenta como o Calibre.

## E livros com proteção contra cópia?

O Museion não remove nem contorna DRM. Um arquivo protegido de uma loja pode até entrar na biblioteca, e depois não abrir direito. Use arquivos sem proteção.

## Os outros veem o que eu leio?

No aplicativo, não. Progresso, marcadores, favoritos e coleções são seus, e os Proprietários não os veem. Quem administra a máquina pode abrir o banco de dados, como em qualquer servidor. Mais em [Pessoas](people.md#what-stays-private).

## Ele liga para casa?

Não. Não há telemetria nem verificação de atualização, e o aplicativo web não carrega nada de outros sites. O servidor conversa com o serviço S3 e o banco de dados que você configurar. Se você abrir as configurações sem chaves de S3 definidas, a biblioteca do S3 pode procurar uma função (role) no seu provedor de nuvem.

## Existe um aplicativo para celular?

Não. Abra sua biblioteca no navegador do celular. Ela precisa de [HTTPS](https.md).

## Funciona com OPDS ou com um Kobo?

Não. Não há catálogo OPDS nem sincronização com o Kobo. Para ler em um leitor de e-books, abra o livro, depois *••• Mais*, *Baixar*, e copie o arquivo para o aparelho.

## Qual o tamanho máximo de uma biblioteca?

Não há um número testado para prometer. O primeiro limite é o seu disco ou bucket, e você pode definir o seu com `LIBRARY_MAX_GB`.

## Que idiomas ele fala?

O aplicativo fala English, Português e Español. Ele segue o seu navegador, e você pode mudar no menu sob o seu nome. Este manual existe em inglês, português e espanhol.

## Venho do Calibre. O que acontece?

Aponte uma [busca de pasta](folders.md) para a sua biblioteca do Calibre. O Museion adiciona os arquivos EPUB, PDF, CBZ e CBR e deixa a pasta como estava.

Ele lê o que está dentro de cada arquivo, inclusive a série que o Calibre grava em um EPUB. Não lê o banco de dados do Calibre, o `metadata.opf` nem o `cover.jpg`. Mudanças que só existem ali não vêm junto. Um livro guardado em dois formatos chega duas vezes.

## Cada pessoa da família pode ter uma conta?

Pode, e deve. Cada uma tem a própria página em cada livro. Veja [Pessoas](people.md).
