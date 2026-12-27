# Está tudo bem?

Na maioria dos dias você sabe que a biblioteca funciona porque alguém está lendo. Quando quiser saber antes que avisem, olhe aqui.

## Pergunte a ela

```sh
curl localhost:8000/health/db
```

`OK` quer dizer que o servidor roda e o banco de dados responde. `/health` confere só o servidor. Nenhum dos dois exige entrar, então um verificador de disponibilidade pode chamar `https://books.example.com/health/db`.

`docker compose ps` mostra o mesmo veredito: `healthy` ou `unhealthy`. Um contêiner doente não é reiniciado só por isso, então alguém precisa olhar.

## Leia os logs

```sh
docker compose logs --since 1h server
```

Há uma linha por pedido, com o resultado. Procure `level=ERROR` e `level=WARN`. Para acompanhar enquanto testa algo, use `docker compose logs -f server`.

## Métricas e alertas

Se você já roda o Prometheus, coloque isto no `.env` e rode `docker compose up -d`:

```sh
METRICS_ADDR=:9090
```

O Prometheus precisa entrar na mesma rede do Docker e ler `server:9090`. As métricas não têm senha, então nunca publique essa porta.

O projeto traz alertas prontos: servidor fora do ar, muitos erros, disco quase cheio, armazenamento falhando, capas travadas. Uma biblioteca cheia e capas das quais o servidor desistiu não geram alerta.

Sem Prometheus? Para uma casa, um verificador de disponibilidade no endereço acima basta. Some uma olhada no espaço livre em disco de vez em quando: disco cheio é o problema que dá para ver chegando.

Seja qual for a escolha, uma verificação que ninguém lê não protege nada. Escolha uma que chegue até você.

Os nomes das métricas e o arquivo de alertas estão em [Monitoring](../../../../docs/reference/monitoring.md#metrics).
