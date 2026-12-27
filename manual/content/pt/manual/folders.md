# Pastas e buscas

Já tem uma estante de arquivos na máquina? O Museion pode ler essa pasta e adicionar o que encontrar, sem tocar em um único arquivo dela.

## Mostre a pasta ao Museion

O servidor roda em um contêiner, então só vê o que você entrega a ele. Na pasta do `compose.yaml`, crie o `compose.override.yaml`, com o seu caminho à esquerda:

```yaml
services:
  server:
    volumes: ["/path/to/books:/library:ro"]
```

`:ro` quer dizer somente leitura. Depois acrescente esta linha ao `.env`, na mesma pasta:

```sh
LIBRARY_PATHS=/library
```

`LIBRARY_PATHS` recebe o caminho dentro do contêiner, o lado direito. Para várias pastas, monte cada uma e liste-as separadas por vírgulas.

Aplique a mudança:

```sh
docker compose up -d
```

O Docker recria o servidor. Os arquivos precisam ser legíveis por qualquer usuário da máquina, porque o Museion não roda como root.

## Procure agora

No aplicativo, abra seu nome e depois *Gerenciar biblioteca*. Em **Pastas no servidor**, aperte *Procurar agora*. Você vê *Procurando…* e, no fim, uma contagem: adicionados, já na biblioteca, com erro.

Deixe a aba aberta até a contagem aparecer. A primeira busca de uma pasta grande demora, e fechar a aba a interrompe.

A busca também entra nas pastas dentro da sua pasta. Ela pega arquivos EPUB, PDF, CBZ e CBR, e passa direto por todo o resto, por arquivos ocultos e por links dentro da pasta.

Os livros adicionados são copiados para a biblioteca. Você precisa de espaço em disco para essa segunda cópia.

## Busca automática

Abra *configurações* e preencha **Minutos entre buscas nas pastas**: no mínimo 15, ou 0 para desligar as buscas agendadas. Aperte *Salvar configurações*. Daí em diante, os arquivos novos aparecem sem você.

Deixe o campo vazio para seguir o `SCAN_INTERVAL` do `.env`, como `SCAN_INTERVAL=6h`. Sem nenhum dos dois, nada é verificado até você pedir.

## O que a busca não faz

Ela não espelha a pasta. Um arquivo que você muda lá chega como um livro novo, ao lado do antigo. Um arquivo que você remove de lá continua na biblioteca.

E um livro que você exclui no aplicativo, com o arquivo ainda na pasta, volta na próxima busca. Para se livrar dele, remova antes o arquivo da pasta.

O restante das regras está em [Ingest](../../../../docs/reference/ingest.md#folder-scans).
