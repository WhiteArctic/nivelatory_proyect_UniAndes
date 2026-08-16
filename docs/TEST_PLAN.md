# Plan de implementación, pruebas y cierre — OKF Platform

Este documento lleva el proyecto desde el código fuente hasta una entrega final reproducible, con énfasis en los seis casos verificables del enunciado, la idempotencia del worker y pruebas manuales de API con Postman.

## 1. Estado objetivo

Al terminar, debe poder demostrarse todo lo siguiente:

1. `docker compose up --build` levanta frontend, API, PostgreSQL, NATS JetStream, MinIO, migraciones y worker.
2. La API responde `202 Accepted` al upload sin esperar la conversión.
3. Un worker procesa en segundo plano y puede escalarse de forma independiente.
4. Documento breve genera `index.md`, `log.md` y `documento.md`.
5. Documento estructurado genera conceptos ordenados y enlazados desde `index.md`.
6. Un bundle incompleto termina `failed`, con `error_code=bundle_invalid`, sin bundle descargable y sin retries innecesarios.
7. Un usuario B no puede consultar ni descargar un job del usuario A aunque conozca su UUID.
8. Una entrega duplicada no genera un segundo efecto final.
9. Un worker obsoleto no puede publicar ni eliminar el bundle ganador de otro worker.
10. Los errores transitorios se reintentan con exponential backoff + jitter; los errores permanentes no se reintentan.
11. El ZIP final puede descargarse por streaming desde MinIO.

## 2. Cambios de robustez incorporados

La versión corregida usa dos capas complementarias de protección de idempotencia:

```text
JetStream message
      │
      ▼
ClaimJob(job, lease_token)
      │
      ├── DB lease con expiración
      └── ACK heartbeat con msg.InProgress()
      │
      ▼
worker procesa
      │
      ▼
bundles/{owner}/{job}/attempt-{lease_token}.zip
      │
      ▼
PublishBundle(job, lease_token)
      │
      ├── el lease actual puede publicar → succeeded
      └── lease obsoleto → publicación rechazada
```

El objeto final ya no usa una key compartida entre ejecuciones. Cada intento tiene una key propia y PostgreSQL conserva la key del ganador. Si un worker obsoleto pierde la carrera, solo puede borrar su propio objeto.

La migración `002_worker_leases.up.sql` agrega `lease_token` y `lease_expires_at` a `jobs`.

## 3. Preparar el repositorio GitHub

Si el repositorio remoto está vacío, clónalo y copia dentro el contenido de este proyecto corregido:

```bash
git clone https://github.com/WhiteArctic/nivelatory_proyect_UniAndes.git
cd nivelatory_proyect_UniAndes
```

Copia todos los archivos del ZIP entregado a la raíz del repositorio. Verifica:

```bash
ls
```

Debes ver al menos:

```text
backend/
frontend/
docs/
postman/
docker-compose.yml
Makefile
README.md
.env.example
```

Después:

```bash
git add .
git commit -m "feat: harden worker idempotency and add test plan"
git push origin main
```

No subas `.env`.

## 4. Prerrequisitos locales

Necesitas:

- Docker Engine o Docker Desktop.
- Docker Compose v2 (`docker compose version`).
- Git.
- Postman Desktop recomendado para seleccionar archivos locales.
- Un descompresor ZIP para inspeccionar los bundles.

No necesitas instalar Go ni Node para ejecutar el proyecto o sus tests porque se construyen dentro de contenedores.

## 5. Crear configuración local

Desde la raíz:

```bash
cp .env.example .env
```

Cambia como mínimo:

```env
POSTGRES_PASSWORD=una-clave-local-fuerte
MINIO_ROOT_PASSWORD=otra-clave-local-fuerte
JWT_SECRET=un-secreto-de-mas-de-32-caracteres-no-reutilizado
```

Para la prueba normal deja:

```env
JOB_MAX_ATTEMPTS=3
NATS_ACK_WAIT=2m
WORKER_PROCESSING_DELAY=0s
WORKER_LEASE_DURATION=90s
WORKER_HEARTBEAT_INTERVAL=30s
WORKER_JOB_TIMEOUT=10m
WORKER_RETRY_BASE_DELAY=2s
WORKER_RETRY_MAX_DELAY=30s
DEMO_FORCE_INVALID_BUNDLE=false
```

La relación importante es:

```text
heartbeat < lease < AckWait
```

Con los defaults:

```text
30s < 90s < 120s
```

## 6. Primer despliegue limpio

Elimina cualquier estado anterior:

```bash
docker compose down -v --remove-orphans
```

Construye y levanta:

```bash
docker compose up --build -d
```

Verifica:

```bash
docker compose ps
```

Debes observar PostgreSQL y NATS saludables, `migrate` terminado correctamente, API saludable, frontend y worker activos.

Mira logs:

```bash
docker compose logs -f api worker
```

Abre:

```text
http://localhost:8080
```

Crea una cuenta y confirma que el frontend puede consultar la API. El proxy Nginx conserva ahora el prefijo `/api/v1` al enviar las solicitudes al backend.

## 7. Verificar migraciones

La migración 002 debe existir en el esquema:

```bash
docker compose exec postgres sh -lc 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT column_name FROM information_schema.columns WHERE table_name = '\''jobs'\'' AND column_name IN ('\''lease_token'\'', '\''lease_expires_at'\'');"'
```

Esperado:

```text
lease_token
lease_expires_at
```

## 8. Ejecutar tests unitarios

```bash
make test
```

O:

```bash
docker compose --profile test run --rm go-test
```

Deben cubrir, entre otros:

- password/JWT;
- documento breve;
- documento estructurado;
- validación de bundle incompleto;
- key de bundle única por ejecución;
- `bundle_invalid` clasificado como permanente;
- retry delay acotado y con jitter.

No continúes si los tests unitarios fallan.

## 9. Ejecutar test de integración de la carrera de idempotencia

Ejecuta:

```bash
make integration-test
```

El test `TestStaleWorkerCannotDeletePublishedBundle` usa PostgreSQL y MinIO reales y reproduce este escenario:

```text
Worker A obtiene lease A
        │
        ▼
lease A expira
        │
        ▼
Worker B obtiene lease B
        │
        ├── duplicate concurrente no puede reclamar
        │
        ▼
Worker B publica winner.zip
        │
        ▼
Worker A intenta publicar con lease A
        │
        └── DB lo rechaza
                │
                ▼
        A elimina solo attempt-A.zip
                │
                ▼
        winner.zip sigue existiendo
```

Criterios del test:

```text
job.status == succeeded
count(bundles where job_id=...) == 1
bundle.object_key == key del worker ganador
objeto ganador existe y conserva sus bytes
objeto del worker obsoleto fue eliminado
```

Este test es la evidencia automatizada principal de la corrección del race encontrado durante la revisión.

## 10. Importar Postman

Importa:

```text
postman/OKF-Platform.postman_collection.json
postman/OKF-Local.postman_environment.json
```

Selecciona el environment **OKF Local**.

La variable base debe ser:

```text
http://localhost:8080/api/v1
```

Postman debe tener habilitado su cookie jar. El backend utiliza la cookie HttpOnly `okf_session`; no necesitas copiar JWT manualmente.

En los requests de upload selecciona manualmente tu archivo local en `Body -> form-data -> file`.

## 11. Prueba Postman — registro y autenticación

Ejecuta **Registrar usuario A**.

Esperado:

```text
HTTP 201
Set-Cookie: okf_session=...
```

Después ejecuta **Consultar /me como A**.

Esperado:

```text
HTTP 200
user.email == user_a_email
```

Prueba también logout y luego `/me`.

Esperado sin cookie:

```text
HTTP 401
error.code = unauthorized
```

## 12. Prueba Postman — upload Markdown y asincronía básica

Usa uno de tus `.md`.

Ejecuta **Subir Markdown**.

Esperado inmediatamente:

```json
{
  "job_id": "<uuid>",
  "status": "queued"
}
```

Status HTTP:

```text
202 Accepted
```

Postman guarda el UUID en `job_id`.

Ejecuta **Consultar job** varias veces.

Transición esperada:

```text
queued -> processing -> succeeded
```

El request de upload no debe esperar a `succeeded`.

## 13. Prueba del bundle resultante

Ejecuta **Descargar bundle** usando `Send and Download`.

Descomprime el archivo.

Para documento breve espera:

```text
index.md
log.md
documento.md
```

Para documento estructurado espera:

```text
index.md
log.md
capitulo-01-*.md
capitulo-02-*.md
...
```

Verifica manualmente:

1. `index.md` enumera todos los conceptos en el mismo orden del documento original.
2. Cada link del índice apunta a un archivo existente.
3. `log.md` registra origen, formato, unidades, transformaciones y resultado de validación.
4. El job contiene `bundle.validation_status = valid` o `valid_with_warnings`.

## 14. Prueba acelerada de heartbeat + duplicado concurrente

Esta prueba demuestra que un job puede durar más que `AckWait` sin ser tomado simultáneamente por otro worker.

Cambia temporalmente `.env`:

```env
NATS_ACK_WAIT=8s
WORKER_LEASE_DURATION=5s
WORKER_HEARTBEAT_INTERVAL=2s
WORKER_PROCESSING_DELAY=15s
DEMO_FORCE_INVALID_BUNDLE=false
```

La relación sigue siendo válida:

```text
2s < 5s < 8s
```

Recrea dos workers:

```bash
docker compose up -d --build --scale worker=2 --force-recreate worker
```

Sigue los logs:

```bash
docker compose logs -f worker
```

En Postman:

1. Sube un Markdown.
2. Inmediatamente ejecuta **Redelivery manual (desarrollo)** con el `job_id` recién creado.
3. Durante los 15 segundos consulta el job.
4. Espera `succeeded`.
5. Descarga el bundle.

Esperado:

```text
status = succeeded
attempt = 1
bundle != null
descarga = 200
```

En logs pueden aparecer mensajes `duplicate delivery deferred`, pero el intento activo mantiene su lease mediante heartbeats.

Comprueba DB, sustituyendo el UUID:

```bash
docker compose exec postgres sh -lc 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT id,status,attempt,lease_token,lease_expires_at FROM jobs ORDER BY created_at DESC LIMIT 5;"'
```

Para el job terminado, `lease_token` y `lease_expires_at` deben volver a `NULL`.

Comprueba que solo existe un bundle por job:

```bash
docker compose exec postgres sh -lc 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT job_id,count(*) FROM bundles GROUP BY job_id HAVING count(*) > 1;"'
```

Esperado:

```text
0 rows
```

Esta prueba combinada con `make integration-test` cubre tanto el duplicate delivery activo como el stale worker después de expirar su lease.

## 15. Prueba de redelivery después de éxito

Con un job ya `succeeded`, ejecuta de nuevo:

```text
POST /demo/jobs/{job_id}/redeliver
```

Esperado:

```text
202 redelivered
```

Después consulta el job.

Debe conservar:

```text
status = succeeded
mismo bundle.id
mismo bundle.sha256
```

La tabla `bundles` debe seguir teniendo una sola fila para ese job.

## 16. Prueba de bundle inválido y error permanente

Restaura los tiempos normales o mantenlos cortos y cambia:

```env
DEMO_FORCE_INVALID_BUNDLE=true
WORKER_PROCESSING_DELAY=0s
```

Recrea worker:

```bash
docker compose up -d --build --force-recreate worker
```

Toma un Markdown válido y renómbralo, por ejemplo:

```text
invalid-estructurado.md
```

En Postman ejecuta la carpeta **Bundle inválido / error permanente**.

El hook elimina `log.md` antes de validar.

Esperado:

```text
status = failed
error_code = bundle_invalid
attempt = 1
bundle ausente
GET /download -> 404
```

El punto importante es `attempt = 1`: `bundle_invalid` es permanente y no consume dos retries inútiles.

Después de la prueba vuelve a:

```env
DEMO_FORCE_INVALID_BUNDLE=false
```

## 17. Prueba de error transitorio y retry/backoff

Esta prueba valida la otra mitad de la política: una dependencia temporalmente caída sí debe reintentarse.

Configura temporalmente:

```env
WORKER_PROCESSING_DELAY=8s
WORKER_RETRY_BASE_DELAY=20s
WORKER_RETRY_MAX_DELAY=40s
DEMO_FORCE_INVALID_BUNDLE=false
```

Recrea worker:

```bash
docker compose up -d --build --force-recreate worker
```

Procedimiento:

1. Sube un Markdown.
2. Confirma que entra en `processing`.
3. Antes de terminar los 8 segundos, detén MinIO:

```bash
docker compose stop minio
```

4. Mira logs del worker:

```bash
docker compose logs -f worker
```

Debe aparecer un error transitorio con:

```text
code=object_storage_error
job retry scheduled
retry_in=<valor con jitter>
```

5. Consulta el job por Postman. Después del primer fallo debe volver a `queued`, con `attempt=1`.
6. Levanta MinIO antes del siguiente intento:

```bash
docker compose start minio
```

7. Espera el retry.

Resultado esperado:

```text
attempt = 2
status = succeeded
```

La demora del retry no es fija: usa exponential backoff con equal jitter, por lo que dos workers que fallen al mismo tiempo no reintentan necesariamente en el mismo instante.

## 18. Prueba de aislamiento multiusuario con Postman

La colección ya encadena el caso.

1. Usuario A crea el job y Postman conserva `job_id`.
2. Ejecuta Logout A.
3. Registra usuario B.
4. Como B ejecuta `GET /jobs/{{job_id}}`.
5. Como B ejecuta `GET /jobs/{{job_id}}/download`.

Esperado en ambos:

```text
404 Not Found
```

No debe ser `403`, porque responder 404 evita confirmar que el UUID ajeno existe.

Después inicia sesión nuevamente como A y confirma que A sí puede consultar/descargar su recurso.

## 19. Prueba con tus archivos HTML

La versión base del proyecto soporta `.md` y `.txt`. El enunciado exige al menos un formato con estructura detectable; HTML es una ampliación opcional, no una obligación del alcance base.

Usa tu HTML como prueba negativa en Postman.

Esperado:

```text
HTTP 415
error.code = unsupported_format
```

Esto demuestra que el backend trata el input como no confiable y aplica allowlist explícita.

Para la demostración funcional positiva usa tus Markdown. Si posteriormente decides implementar HTML como bonus, esta prueba deberá cambiar de `415` a una prueba de conversión exitosa.

## 20. Pruebas negativas adicionales de endpoints

Verifica al menos:

```text
POST /documents sin campo file        -> 400 missing_file
POST /documents con .html              -> 415 unsupported_format
GET  /jobs/not-a-uuid                  -> 400 invalid_job_id
GET  /me sin sesión                    -> 401 unauthorized
GET  /jobs/{uuid-ajeno}                -> 404 not_found
GET  /jobs/{failed}/download           -> 404 not_found
```

También prueba un archivo vacío y uno que exceda `MAX_UPLOAD_BYTES` si quieres demostrar límites de entrada.

## 21. Prueba frontend E2E final

Restaura `.env`:

```env
NATS_ACK_WAIT=2m
WORKER_PROCESSING_DELAY=0s
WORKER_LEASE_DURATION=90s
WORKER_HEARTBEAT_INTERVAL=30s
WORKER_JOB_TIMEOUT=10m
WORKER_RETRY_BASE_DELAY=2s
WORKER_RETRY_MAX_DELAY=30s
DEMO_FORCE_INVALID_BUNDLE=false
```

Haz un reset completo:

```bash
docker compose down -v --remove-orphans
docker compose up --build -d
```

Desde navegador:

1. Registro.
2. Login si corresponde.
3. Upload de Markdown estructurado.
4. Ver job pasar a completado.
5. Descargar ZIP.
6. Upload de documento breve.
7. Verificar ZIP mínimo.

No uses los hooks de demo activados en la configuración final que vas a entregar.

## 22. Regresión final antes de push

Ejecuta en este orden:

```bash
make test
make integration-test
docker compose ps
docker compose logs --tail=100 api worker
```

Después realiza un smoke test Postman de:

```text
register -> me -> upload -> get job -> download
```

Y un smoke test de aislamiento:

```text
A crea job -> B consulta -> 404
```

## 23. Revisión de Git antes de entrega

```bash
git status
git diff --check
```

Asegúrate de que no aparece `.env`:

```bash
git status --short
```

Después:

```bash
git add .
git commit -m "test: validate async OKF flow and idempotent workers"
git push origin main
```

Desde otra carpeta temporal puedes comprobar reproducibilidad:

```bash
git clone https://github.com/WhiteArctic/nivelatory_proyect_UniAndes.git okf-clean
cd okf-clean
cp .env.example .env
# ajusta secretos
docker compose up --build
```

Esta última prueba es especialmente importante porque el enunciado evalúa despliegue reproducible desde el repositorio.

## 24. Secuencia recomendada para el video

Usa este orden para no perder tiempo durante la sustentación:

```text
1. Diagrama de arquitectura.
2. docker compose up desde entorno limpio.
3. Registro/login y upload estructurado.
4. Mostrar 202 inmediato y job processing.
5. Descargar y abrir bundle estructurado.
6. Subir documento breve y abrir bundle mínimo.
7. Demostrar duplicado sin segundo bundle.
8. Demostrar aislamiento con usuario B.
9. Activar/mostrar caso controlado de bundle inválido.
10. Recorrido de código: upload -> outbox -> NATS -> ClaimJob -> heartbeat -> process -> PublishBundle -> ACK.
11. Mostrar test de integración de stale worker.
12. Cerrar con limitaciones: HTML/PDF/DOCX opcionales, métricas avanzadas y cancelación no incluidas.
```

Para el recorrido de idempotencia explica explícitamente estas tres garantías:

```text
1. Lease fencing en PostgreSQL: solo el lease vigente puede modificar el job.
2. msg.InProgress(): un worker sano evita redelivery por AckWait durante trabajos largos.
3. Object key por lease: un worker perdedor nunca elimina el objeto ganador.
```

## 25. Criterio de "listo para entregar"

Considera el proyecto listo únicamente cuando se cumpla simultáneamente:

```text
[PASS] despliegue limpio
[PASS] unit tests
[PASS] integration idempotency test
[PASS] Postman flujo exitoso
[PASS] async prolongado
[PASS] duplicado concurrente
[PASS] bundle inválido attempt=1 / bundle_invalid
[PASS] retry transitorio recuperable
[PASS] aislamiento multiusuario
[PASS] ZIP mínimo y estructurado válidos
[PASS] .env de entrega con hooks desactivados
[PASS] clone limpio desde GitHub vuelve a levantar
```
