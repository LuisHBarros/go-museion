# Primeira conta e token

Uma biblioteca nova não tem contas. Em um minuto você tem a primeira, a conta que é dona do lugar.

## Abra a página de entrada

Vá para o endereço da sua biblioteca, ou para `http://localhost:8000` na máquina onde ela roda. Aperte *Configurar esta biblioteca*. Um formulário se abre com o mesmo título.

![O formulário da primeira conta, com campos para o token de configuração, nome de usuário, e-mail e senha](../../../shots/setup.light.jpg "A primeira conta pede uma coisa a mais: o token de configuração.")

## Preencha

1. **Token de configuração.** O que o servidor imprimiu no log. [Instalar com Docker](install.md) mostra como achá-lo.
2. **Nome de usuário.** De 4 a 64 caracteres: `a` a `z`, números, `_`, `.` e `-`. Sem espaços, sem acentos. Maiúsculas viram minúsculas.
3. **E-mail.** Cada endereço pode ter uma conta.
4. **Senha.** Pelo menos seis caracteres, com uma letra, um número e um símbolo. *Mostrar* permite conferir o que você digitou.

Aperte *Criar primeira conta*. Você entra e vê *Suas estantes estão vazias*, com um botão para *Adicionar livros*. É a resposta certa.

Se o formulário reclamar, leia a linha vermelha. Ela aponta um problema por vez.

Sua sessão fica em um cookie que o navegador só guarda sobre HTTPS, ou na própria máquina do servidor. Por isso, de outro dispositivo em um endereço `http://` simples, não dá para entrar. Veja [HTTPS](https.md).

## O que é o proprietário

Essa primeira conta é o *Proprietário*. Um proprietário adiciona, edita e exclui livros, cria contas para outras pessoas e muda as configurações do servidor. Qualquer outra pessoa é um *Leitor*, que lê. Veja [Pessoas](people.md).

O token existe porque a primeira conta recebe tudo isso. Sem ele, quem encontrasse seu servidor novo primeiro poderia ficar com ele.

Há um cuidado a tomar: **não existe link de "esqueci minha senha"**, nem comando que a redefina. Outro proprietário pode criar uma senha nova para você. Se você é o único proprietário, guarde a senha em um lugar seguro.

## Um token perdido

Você não perde nada. Enquanto não existir nenhuma conta, reinicie o servidor e leia o log de novo:

```sh
docker compose restart
docker compose logs server | grep setup_token
```

Cada início imprime um token novo, então pegue o último. Os antigos deixam de valer.

Se preferir escolher o token, defina `SETUP_TOKEN`, com pelo menos 16 caracteres, antes de o servidor iniciar. Veja [First account](../../../../docs/reference/auth.md#first-account).

Depois que a primeira conta existe, o token não serve para mais nada. Pessoas novas não conseguem se cadastrar sozinhas, a não ser que você abra o cadastro.

A seguir: [adicione seus primeiros livros](first-books.md).
