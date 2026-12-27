# Tokens e cookies

Como o seu cliente prova quem é, quanto tempo isso dura e o que uma página web em outro endereço pode e não pode fazer.

## Escolha um

Um programa, um script ou um app de celular deve usar o **token** de [sua primeira requisição](index.md), enviado como `Authorization: Bearer $TOKEN`.

Uma página web servida do mesmo endereço que o servidor deve pedir um **cookie**. Assim os scripts dela nunca veem o token e não têm como vazá-lo.

```sh Entre para receber um cookie
curl -i -c jar localhost:8000/auth/login \
  -H "X-Museion-Client: my-app" \
  -d '{"username": "reader",
       "password": "Sample-pass-1!",
       "cookie": true}'
```

```text 200 OK
Set-Cookie: __Host-museion=24SSB...; Path=/;
  Expires=Sun, 27 Dec 2026 17:16:10 GMT;
  HttpOnly; Secure; SameSite=Strict

{"expires_at":"2026-12-27T17:16:10.10658Z"}
```

Em HTTP puro, os navegadores só guardam um cookie assim no `localhost`. Por isso o servidor recusa com `400` um login por cookie vindo de qualquer outra página `http://`. Melhor que um login que parece funcionar e depois não funciona.

## Envie X-Museion-Client

Com um cookie, toda requisição que não seja `GET` nem `HEAD` precisa do cabeçalho `X-Museion-Client`. Qualquer valor serve. O próprio login também precisa.

```sh Saia sem o cabeçalho
curl -X POST localhost:8000/auth/logout -b jar
```

```json 403 Forbidden
{
  "error": "a request with the session cookie needs the header X-Museion-Client"
}
```

O motivo: outro site consegue fazer um navegador enviar o seu cookie, mas não consegue acrescentar este cabeçalho. Com um token bearer você não precisa dele. Se uma requisição tiver os dois, o token vence.

## Mantenha a sessão viva

Uma sessão dura 3 horas, a menos que o proprietário tenha escolhido outro prazo. Quando você a usa e resta menos da metade desse tempo, ela é renovada, até 30 dias depois do login.

Um cookie renovado é enviado de novo. Um token continua o mesmo, e nada na resposta informa o novo fim. Não pare de usar um token porque o `expires_at` passou. Use-o até receber `401` e então entre de novo.

## Encerre sessões

- `POST /auth/logout` encerra esta sessão.
- `DELETE /auth/sessions` encerra todas as suas, inclusive esta.
- `POST /auth/password` muda a sua senha e encerra as suas outras sessões.

Cada uma responde `204`.

## Não adivinhe senhas

Depois de 5 logins falhos para um nome de usuário em 15 minutos, o próximo login responde `429`, mesmo com a senha certa. O proprietário pode mudar os dois números.

```sh A sexta tentativa
curl -i localhost:8000/auth/login \
  -d '{"username": "reader",
       "password": "Wrong-pass-1!"}'
```

```text 429 Too Many Requests
Retry-After: 900

{"error":"too many failed logins, try again later"}
```

Espere o número de segundos em `Retry-After`. Há também um limite por endereço de cliente, dez vezes maior.

## Uma página web em outro endereço

Um navegador bloqueia uma página assim, a menos que o proprietário inclua a origem dela em [`CORS_ORIGINS`](../../../../docs/reference/configuration.md). Então:

- Use um token. O cookie não viaja entre sites.
- Você pode enviar `Authorization` e `Content-Type`, e nenhum outro cabeçalho seu.
- Seu script não consegue ler `Retry-After` nem `X-Request-ID`. Espere um tempo fixo depois de um `429` ou `503`.

Programas fora de um navegador podem ignorar tudo isso. Mais em [sessões e cookies](../../../../docs/reference/auth.md#sessions-and-cookies).
