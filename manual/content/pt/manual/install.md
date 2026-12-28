# Instalar com Docker

Três comandos, e sua biblioteca está no ar. Você precisa do [Docker com Compose](https://docs.docker.com/compose/install/) e de uma pasta vazia.

No Linux, o instalador pode fazer tudo isso por você, inclusive criar a conta: veja [Compose](../../../../docs/reference/deployment.md#compose). Para fazer à mão:

## Suba o servidor

Baixe o `compose.yaml` da [última release](https://github.com/LuisHBarros/go-museion/releases/latest) para a pasta. Depois, nessa pasta:

```sh
docker compose up -d
```

O Docker baixa o Museion, cria o banco de dados e inicia tudo. A primeira vez leva um minuto.

## Confira se está no ar

```sh
curl localhost:8000/health/db
```

A resposta é `OK`. Se não for, `docker compose logs` diz o motivo.

## Pegue o token de configuração

A primeira pessoa que se cadastra fica dona da biblioteca, então o Museion quer uma prova de que é você. Ele imprime um token que só quem tem acesso à máquina consegue ver:

```sh
docker compose logs server | grep setup_token
```

Copie o que vem depois de `setup_token=`. Reiniciou o servidor antes de usar? Peça de novo: cada início imprime um novo.

## Abra

Vá para `http://localhost:8000` **na mesma máquina**. Você vê a página de entrada e um botão que diz *Configurar esta biblioteca*.

> **Em outro dispositivo?** Ainda não vai dar para entrar. O navegador só mantém sua sessão sobre HTTPS, ou na própria máquina. É de propósito, e o capítulo sobre HTTPS mostra como dar à biblioteca um endereço só dela.
