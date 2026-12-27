# Backup e restauração

Seus livros, suas contas e a página de cada um estão em uma única máquina, e discos morrem. Aqui está o que copiar, com que frequência e como saber que funciona.

## O que copiar

- O **volume de dados**: arquivos dos livros, capas e, com SQLite, o banco de dados.
- Com PostgreSQL ou MySQL, um **dump** do banco, feito no mesmo dia.
- Com [S3](storage.md), o **bucket**, ou ative o versionamento dele.
- O `.env` e seus arquivos do compose.

## Em linhas gerais

Pare o servidor, copie, inicie de novo. Um arquivo SQLite copiado em uso pode sair corrompido, então não pule a parada. Sua biblioteca fica fora do ar enquanto a cópia durar.

Os comandos exatos estão em [Backup](../../../../docs/reference/backup.md#backup). Rode-os na pasta do `compose.yaml`. No fim você tem o `museion-data.tar.gz` e, com outro banco, também o `museion.sql`.

Depois leve a cópia **para fora da máquina**. Um backup no mesmo disco é uma segunda cópia do mesmo dia ruim.

## Um hábito para manter

Faça backup antes de toda [atualização](upgrades.md), e em um dia fixo: toda semana se chegam livros com frequência, todo mês se não. Guarde alguns antigos. Um erro muitas vezes é notado tarde.

## Restaure

Uma restauração troca a biblioteca inteira pela do backup. Pegue o banco e os arquivos do mesmo dia e siga [Restore](../../../../docs/reference/backup.md#restore). Não passe de um comando que falhou.

Logo depois de iniciar, abra *configurações* e coloque **Horas entre limpezas** em 0, se não estava. O banco antigo não conhece arquivos mais novos, e a limpeza exclui o que ele não conhece.

## Ensaie uma vez

Um backup nunca restaurado é uma esperança. Em outra máquina, ou em um notebook sobrando, faça a restauração com uma cópia de verdade. Depois, nessa máquina:

1. Entre com a senha de sempre.
2. Veja seus livros e capas.
3. Abra um livro e confira se está na página certa.

Se seus livros estão no S3, não dê as chaves do S3 ao ensaio. Ele usaria o mesmo bucket da biblioteca real, e uma exclusão lá apagaria seus livros. Esses livros não vão abrir no ensaio; as contas e o catálogo ainda mostram que o backup está bom.
