# Configurações da biblioteca

Algumas configurações mudam o comportamento da biblioteca, sem reiniciar. Os padrões são sensatos. Aqui está quando sair deles.

Abra seu nome, depois *Gerenciar biblioteca*, depois *configurações*. Mude o que precisar e aperte *Salvar configurações*. Você vê *Salvo*.

![A página de configurações, com nome da biblioteca, cadastro, limites e prazos escritos como frases curtas](../../../shots/server-settings.light.jpg "Configurações que se leem como frases.")

## O nome

**A biblioteca se chama** define o nome no topo do aplicativo. Dê a ela o nome da sua família, do seu apartamento ou do seu gato.

## Quem pode se cadastrar

**O cadastro está** *fechado* ou *aberto*. Deixe fechado e [adicione as pessoas você mesmo](people.md). Abra por uma noite se muita gente quiser entrar, depois feche.

## Arquivos grandes

**Tamanho máximo do arquivo em MB** importa quando um quadrinho grande é recusado. Dá para subir até o `UPLOAD_MAX_MB` do `.env`, que é 1024 se você não definir outro. Para mais, aumente-o primeiro e rode `docker compose up -d`. Vazio quer dizer: use esse valor.

## Buscas nas pastas

**Minutos entre buscas nas pastas** é para [pastas verificadas](folders.md). Uma vez por hora, ou menos, é o bastante para a maioria das casas.

## Continuar conectado

**Horas por sessão** é 3. Uma sessão em uso se renova sozinha, até 30 dias depois da entrada, então isso é principalmente quanto tempo um dispositivo parado continua conectado. Se o seu tablet pede a senha todo fim de semana, aumente. A mudança vale a partir da próxima entrada.

## Senhas erradas

**Tentativas de senha incorreta permitidas** (5) e **Minutos de bloqueio** (15) atrasam quem tenta adivinhar. Aumente um pouco o primeiro em uma casa de digitadores otimistas. Não o aumente muito em uma biblioteca que a internet alcança.

## Quadrinhos em uma máquina pequena

**Memória para quadrinhos em MB** limita a memória que as páginas de quadrinhos podem usar, 200 por padrão. Aumente se quem lê quadrinhos vir o servidor responder que está ocupado. Diminua em uma máquina muito pequena.

## Limpeza

**Horas entre limpezas** é 0, ou seja, desligada. A limpeza exclui arquivos que nenhum livro usa. Leia [sobre arquivos sem uso](storage.md#unused-files) antes de ligá-la, e coloque em 0 logo depois de [restaurar um backup](backup.md), ou livros mais novos podem ser excluídos como sem uso.

Todos os intervalos estão em [Server options](../../../../docs/reference/settings.md#options).
