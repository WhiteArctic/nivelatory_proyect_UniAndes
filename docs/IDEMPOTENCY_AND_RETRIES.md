# Idempotencia, leases y retries del worker

## Problema corregido

La implementación inicial usaba el mismo umbral de dos minutos para `AckWait` y para considerar un job `processing` como recuperable. Si una conversión real superaba ese tiempo, una segunda entrega podía reclamar el mismo job mientras el primer worker seguía vivo. Ambos escribían la misma key de MinIO y el worker que perdía el `UNIQUE(job_id)` podía borrar el objeto final del ganador.

## Diseño actual

Cada ejecución crea un UUID `lease_token`.

`ClaimJob` solo permite:

```text
queued -> processing
```

o:

```text
processing con lease vencido -> processing con nuevo lease
```

Mientras trabaja, el worker extiende periódicamente:

```text
PostgreSQL lease_expires_at
JetStream AckWait mediante msg.InProgress()
```

Todos los cambios terminales están fenced por `lease_token`:

```text
ReleaseForRetry
FailJob
PublishBundle
```

Un worker cuyo token ya no coincide no puede modificar el job.

## Object storage

La key final de cada ejecución es inmutable y única:

```text
bundles/{owner_id}/{job_id}/attempt-{lease_token}.zip
```

PostgreSQL registra qué key ganó. Un intento obsoleto elimina únicamente su propia key.

## Política de errores

Errores permanentes, por ejemplo:

```text
bundle_invalid
source_invalid_utf8
source_checksum_mismatch
source_too_large
```

se marcan `failed` inmediatamente.

Errores transitorios, por ejemplo:

```text
database_error
object_storage_error
object_read_error
worker_io_error
lease_heartbeat_failed
queue_heartbeat_failed
```

se liberan a `queued` y se reintentan hasta `max_attempts`.

El delay usa exponential backoff con equal jitter y queda limitado por:

```text
WORKER_RETRY_BASE_DELAY
WORKER_RETRY_MAX_DELAY
```

## Invariantes

La implementación busca preservar estas invariantes:

```text
un job tiene como máximo un bundle en PostgreSQL
solo el lease vigente puede publicar
un stale worker no puede fallar/reencolar/publicar el job de otro lease
cada ejecución escribe una object key distinta
solo la key referenciada por la fila bundles es el resultado publicado
un bundle inválido nunca se publica
```

## Limitación conocida

Si el proceso muere exactamente después de subir `attempt-{lease}.zip` y antes de ejecutar `PublishBundle`, ese objeto de intento puede quedar huérfano. No se referencia desde `bundles` y no afecta la descarga ni la unicidad del resultado, pero una plataforma de larga vida debería añadir una tarea de garbage collection/lifecycle para borrar objetos de intentos antiguos no referenciados.
