# ¿Está bien?

Casi siempre te enteras de que la biblioteca funciona porque alguien está leyendo. Cuando quieras saberlo antes de que te avisen, mira aquí.

## Pregúntale

```sh
curl localhost:8000/health/db
```

`OK` significa que el servidor funciona y su base de datos responde. `/health` comprueba solo el servidor. Ninguno pide iniciar sesión, así que un monitor de disponibilidad puede llamar a `https://books.example.com/health/db`.

`docker compose ps` muestra el mismo veredicto: `healthy` o `unhealthy`. Un contenedor unhealthy no se reinicia solo por eso, así que alguien tiene que mirar.

## Lee los registros

```sh
docker compose logs --since 1h server
```

Hay una línea por petición, con su resultado. Busca `level=ERROR` y `level=WARN`. Para seguirlos mientras pruebas algo, usa `docker compose logs -f server`.

## Métricas y alertas

Si ya usas Prometheus, pon esto en `.env` y ejecuta `docker compose up -d`:

```sh
METRICS_ADDR=:9090
```

Prometheus debe unirse a la misma red de Docker y leer `server:9090`. Las métricas no tienen contraseña, así que nunca publiques ese puerto.

El proyecto incluye alertas listas: el servidor está caído, hay muchos errores, el disco está casi lleno, el almacenamiento falla una y otra vez, las portadas están atascadas. Una biblioteca llena y las portadas abandonadas no generan alerta.

¿Sin Prometheus? En una casa basta con un monitor de disponibilidad sobre la dirección de arriba. Añade de vez en cuando una mirada al espacio libre en disco: un disco lleno es el problema que se ve venir.

Elijas lo que elijas, una comprobación que nadie lee no protege nada. Elige una que te llegue.

Los nombres de las métricas y el archivo de alertas están en [Supervisión](../../../../docs/reference/monitoring.md#metrics).
