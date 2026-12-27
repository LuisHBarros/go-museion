# HTTPS e celulares

Para ler em um celular ou tablet, sua biblioteca precisa de um endereço que comece com https. Você coloca um proxy reverso na frente e confere.

## Por quê

Depois que você entra, o navegador mantém a sessão em um cookie. Ele só guarda esse cookie sobre HTTPS, ou na própria máquina. Em HTTP puro, sua senha também cruzaria a rede para qualquer um nela ler. Por isso o Museion se recusa, de propósito.

O Compose também só deixa a própria máquina se conectar. As duas coisas se resolvem com um proxy reverso: um pequeno servidor que fala HTTPS com o mundo e repassa os pedidos ao Museion.

## O que o proxy precisa fazer

Use o proxy reverso que quiser. Ele precisa:

- ter um certificado em que os navegadores confiem e responder em HTTPS;
- repassar os pedidos para `127.0.0.1:8000`;
- definir o `X-Forwarded-For`, ou acrescentar a ele o endereço do cliente;
- estar indicado em `TRUSTED_PROXIES`.

Livros são grandes, então confira também se o proxy aceita envios grandes e espera pedidos lentos.

Você precisa de um nome também, como `books.example.com`, que aponte para a sua máquina.

## Um exemplo

Com o [Caddy](https://caddyserver.com) na mesma máquina, este é um exemplo da configuração inteira:

```
books.example.com {
    reverse_proxy 127.0.0.1:8000
}
```

Ele consegue o certificado sozinho. Com outro proxy, faça as mesmas quatro coisas do jeito dele.

## Indique o proxy

O Museion conta as senhas erradas por endereço. A não ser que ele confie no proxy, todos parecem vir de um só endereço, e os erros de uma pessoa podem bloquear todas.

Pergunte ao Docker qual endereço o proxy tem, visto de dentro do contêiner:

```sh
docker inspect -f '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' $(docker compose ps -q server)
```

Ele imprime algo como `172.18.0.1`. Coloque no `.env`, com `/32` depois, e rode `docker compose up -d`:

```sh
TRUSTED_PROXIES=172.18.0.1/32
```

Isso vale para um proxy na mesma máquina, sem mexer no `MUSEION_BIND`. Se você abriu a porta para outras máquinas, elas poderiam chegar pelo mesmo gateway e fingir ser qualquer um.

## Confira pelo celular

![A página de um livro em um celular, com a capa e o botão de continuar a leitura](../../../shots/book-phone.light.jpg "Um livro, no celular.")

1. Desligue o Wi-Fi, se a biblioteca deve funcionar fora de casa. Abra `https://books.example.com/health/db`. Aparece `OK`, sem aviso de certificado.
2. Abra `https://books.example.com` e entre. Você continua conectado depois de recarregar.
3. Como Proprietário, mude uma configuração no celular e abra *histórico*. O endereço ao lado dela deve ser o do seu celular, não o do proxy.

## Como fica sem HTTPS

De outro dispositivo, com a porta fechada como vem, o navegador nem alcança a biblioteca. Se você abriu a porta e usa `http://`, a página de entrada aparece, mas ao tentar entrar a resposta é: *logging in from a browser needs HTTPS: over plain HTTP it does not keep the session cookie*.

Mais em [Deployment](../../../../docs/reference/deployment.md#tls) e [Reverse proxies](../../../../docs/reference/configuration.md#reverse-proxies).
