# OKF Converter

Plataforma multiusuario que convierte documentos Markdown o texto estructurado en bundles de conocimiento compatibles con la definición operativa de Open Knowledge Format (OKF). El proyecto está diseñado para la asignatura ISIS4426: prioriza asincronía verificable, aislamiento de propietarios, idempotencia y un despliegue local reproducible.

## Inicio rápido

Requisitos: Docker Engine con Docker Compose v2. No se requiere Go ni Node instalados en la máquina anfitriona.

```bash
cp .env.example .env
# Edita los tres secretos de .env antes de continuar.
docker compose up --build
```

Abre [http://localhost:8080](http://localhost:8080), crea una cuenta, sube `backend/testdata/brief.md` o `backend/testdata/structured.md` y espera el estado **Completado**. La descarga entrega un archivo ZIP con:

```text
bundle.zip
├── index.md
├── log.md
└── documento.md | capitulo-XX-*.md
```

Para detener el entorno:

```bash
docker compose down
```

Para borrarlo por completo, incluidos los datos de demostración:

```bash
docker compose down -v --remove-orphans
```

## Arquitectura

```mermaid
flowchart LR
    browser["Navegador"] --> web["React / Nginx"]
    web --> api["API Go sin estado"]
    api --> db[(PostgreSQL)]
    api --> objects[(MinIO)]
    api --> queue["NATS JetStream"]
    queue --> worker["Workers Go escalables"]
    worker --> db
    worker --> objects
```

| Servicio | Rol | Persistencia |
|---|---|---|
| `frontend` | Interfaz React compilada y servida por Nginx. El proxy evita CORS. | Ninguna |
| `api` | Autentica, transmite el archivo a MinIO, crea el job y publica el outbox. | Ninguna local |
| `worker` | Consume jobs, segmenta, valida, comprime y publica bundles. | Solo staging efímero durante la conversión |
| `postgres` | Usuarios, documentos, jobs, bundles, eventos y outbox transaccional. | Volumen `postgres_data` |
| `nats` | Mensajería durable at-least-once con `ack` explícito. | Volumen `nats_data` |
| `minio` | Originales y bundles ZIP privados, compatibles con S3. | Volumen `minio_data` |

Los componentes internos no exponen puertos al host. El único puerto publicado es `8080` por el frontend.

## Flujo de un trabajo

1. `POST /api/v1/documents` recibe un multipart con un `.md` o `.txt`.
2. La API valida extensión, tamaño y nombre; transmite los bytes a MinIO mientras calcula SHA-256. No usa `ParseMultipartForm` ni escribe archivos en su contenedor.
3. En una transacción PostgreSQL crea `document`, `job(status=queued)`, evento y un registro de outbox.
4. La API intenta publicar `jobs.created` en JetStream y responde `202 Accepted` con `job_id`. Si NATS falla temporalmente, el despachador de outbox reintenta.
5. Un worker reclama el job con un `lease_token` atómico, recupera el original, genera el bundle y mantiene vivo tanto el lease PostgreSQL como el `AckWait` de JetStream mediante heartbeat (`msg.InProgress()`).
6. Cada ejecución sube a una key única `bundles/{owner}/{job}/attempt-{lease_token}.zip`. `PublishBundle` está fenced por el lease vigente y la fila `bundles` mantiene `UNIQUE(job_id)`, por lo que un stale worker no puede publicar ni borrar el objeto ganador.
7. Errores permanentes como `bundle_invalid` fallan sin retry; errores transitorios se reintentan con exponential backoff + jitter hasta `JOB_MAX_ATTEMPTS`.

## Endpoints

| Método | Ruta | Resultado |
|---|---|---|
| `POST` | `/api/v1/auth/register` | Crea usuario y cookie de sesión HttpOnly. |
| `POST` | `/api/v1/auth/login` | Inicia sesión. |
| `POST` | `/api/v1/auth/logout` | Elimina la sesión. |
| `GET` | `/api/v1/me` | Usuario actual. |
| `POST` | `/api/v1/documents` | Recibe campo multipart `file`; retorna `202 { job_id, status }`. |
| `GET` | `/api/v1/jobs` | Últimos 50 trabajos del propietario autenticado. |
| `GET` | `/api/v1/jobs/{id}` | Estado y bundle del propietario. |
| `GET` | `/api/v1/jobs/{id}/download` | Transmite el ZIP ya publicado. |
| `POST` | `/api/v1/demo/jobs/{id}/redeliver` | Solo desarrollo: republica el mismo `job_id` para probar idempotencia. |

Una consulta o descarga de un id ajeno responde `404`, no `403`, para no confirmar la existencia del recurso.

## Seguridad y límites

- Contraseñas con Argon2id y comparación de tiempo constante.
- Cookie JWT HttpOnly, `SameSite=Lax`, 8 horas de duración. En producción activa `APP_ENV=production` para añadir `Secure`.
- Cada consulta de job se filtra por `owner_id`; ocultar botones en React no es un control de seguridad.
- MinIO es privado y no se publica al host. Los objetos usan prefijos por propietario y recurso.
- Allowlist `.md`/`.txt`, límite predeterminado de 10 MB, nombres saneados y validación UTF-8 en el worker.
- La validación bloquea publicación si faltan `index.md`/`log.md`, no existe concepto, o un enlace interno del índice es inseguro o no resuelve.
- La API no guarda trabajos ni archivos en memoria o en disco local entre solicitudes. El staging temporal existe únicamente dentro del worker.
- Variables y secretos están fuera del código en `.env`. Usa secretos distintos y largos fuera de desarrollo.

## Escalar workers

La API no necesita escalar para procesar más conversiones. Para ejecutar dos consumidores:

```bash
docker compose up --build --scale worker=2
```

JetStream entrega al menos una vez. La idempotencia se implementa con tres defensas: lease fencing en PostgreSQL, heartbeat de JetStream para trabajos largos y una object key distinta por ejecución. `UNIQUE(job_id)` conserva un único bundle publicado.

Los tiempos se configuran con `NATS_ACK_WAIT`, `WORKER_LEASE_DURATION` y `WORKER_HEARTBEAT_INTERVAL`; debe cumplirse `heartbeat < lease < AckWait`.

## Pruebas

Ejecuta las pruebas unitarias de Go dentro de un contenedor:

```bash
docker compose --profile test run --rm go-test
```

Cubren password/JWT, documento breve, documento estructurado, bundle incompleto, clasificación de errores, retry delay y key única por ejecución. Los fixtures están en `backend/testdata/`.

La carrera de idempotencia se prueba contra PostgreSQL y MinIO reales:

```bash
make integration-test
```

El test hace expirar el lease de un worker, deja publicar a un segundo worker y verifica que el stale worker no pueda publicar un segundo bundle ni eliminar el objeto ganador.

Para pruebas manuales de endpoints importa en Postman:

```text
postman/OKF-Platform.postman_collection.json
postman/OKF-Local.postman_environment.json
```

El procedimiento completo está en [`docs/TEST_PLAN.md`](docs/TEST_PLAN.md) y el diseño de idempotencia en [`docs/IDEMPOTENCY_AND_RETRIES.md`](docs/IDEMPOTENCY_AND_RETRIES.md).

Para construir únicamente el frontend fuera de Docker:

```bash
cd frontend
npm install
npm run build
```

## Checklist de sustentación

1. **Despliegue limpio:** ejecutar `docker compose down -v --remove-orphans` y `docker compose up --build`; mostrar que la aplicación responde en `localhost:8080`.
2. **Flujo completo:** cargar `structured.md`, mostrar respuesta inmediata/estado en cola, esperar resultado y descargar el ZIP. Abrir `index.md`, `log.md` y los conceptos.
3. **Documento breve:** cargar `brief.md`; mostrar `index.md`, `log.md` y `documento.md`.
4. **Asincronía:** fijar temporalmente `WORKER_PROCESSING_DELAY=12s` en `.env`, reiniciar, cargar un documento y mostrar que la API devuelve antes de acabar. La conversión continúa aunque se abandone la página.
5. **Aislamiento:** crear dos cuentas en sesiones distintas; con la segunda visitar `GET /api/v1/jobs/{id-de-la-primera}` usando las herramientas de red del navegador o `curl`. Debe retornar 404 sin datos.
6. **Redelivery sin duplicado:** escalar a dos workers, usar un `WORKER_PROCESSING_DELAY` y ejecutar `POST /api/v1/demo/jobs/{id}/redeliver` mientras el job está `processing`. El segundo delivery queda diferido por el lease; el job termina con `attempt=1` y un solo bundle. Repetir después de `succeeded` para demostrar idempotencia terminal.
7. **Race de stale worker:** ejecutar `make integration-test` y mostrar que un lease vencido no puede publicar ni eliminar el objeto del worker ganador.
8. **Bundle incompleto:** para un ensayo controlado, fijar `DEMO_FORCE_INVALID_BUNDLE=true`, reiniciar y subir un archivo llamado `invalid-ejemplo.md`. El worker remueve `log.md` solamente en este modo de desarrollo, la validación falla con `error_code=bundle_invalid`, `attempt=1` y no se habilita descarga. Restaurar `false` antes de la entrega final.

El hook de bundle inválido está aislado por configuración: el valor es `false` por defecto y la aplicación se niega a arrancar si se activa en producción.

## Decisiones de alcance

La primera entrega deliberadamente soporta Markdown y texto con encabezados H1/H2. Es el formato estructurado requerido y permite probar el valor arquitectónico completo sin introducir parsers pesados de PDF/DOCX. Extensiones previstas: parsers por formato detrás de una interfaz `Converter`, extracción de assets, cancelación, métricas y reintentos operados por interfaz.

## Uso de IA

El enunciado permite agentes de IA. Declarar en la sustentación que se emplearon para diseño, generación inicial de código, revisión y documentación; explicar y demostrar las decisiones técnicas tomadas por el equipo.
