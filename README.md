# TicketFlow

Plataforma de gestión de incidencias de soporte técnico para varias organizaciones: API REST JSON,
panel web renderizado en servidor, roles, tickets, informes, exportación, auditoría y
notificaciones.

## Instalación

Requisitos: **Go 1.27.5**. No hace falta CGO, base de datos ni ningún servicio externo.

Desde la raíz del proyecto:

```sh
go version                                  # debe mostrar go1.27.5
go mod download                             # descarga las dependencias (requiere red la primera vez)
go mod verify                               # comprueba su integridad
CGO_ENABLED=0 go build -o ticketflow ./cmd/ticketflow
```

## Ejecución

```sh
TICKETFLOW_SEED_PASSWORD='elige-Una-Clave-larga-1' ./ticketflow
```

También sin compilar antes: `go run ./cmd/ticketflow`. El programa busca `fixtures/` en el
directorio actual; si se ejecuta desde otro sitio, indica la ruta con `TICKETFLOW_FIXTURES_DIR`.

Panel: <http://localhost:8080/app/login> · API: `http://localhost:8080/api/v1`

La base de datos vive en memoria: se crea al arrancar desde `fixtures/` y se pierde al parar.

La cookie del panel es `Secure`. Chrome y Firefox la aceptan en `http://localhost`;
Safari y cualquier acceso remoto necesitan HTTPS (`TICKETFLOW_TLS_CERT` y `TICKETFLOW_TLS_KEY`).

## Configuración

| Variable | Por defecto | Descripción |
|---|---|---|
| `TICKETFLOW_ADDR` | `127.0.0.1:8080` | Dirección de escucha |
| `TICKETFLOW_FIXTURES_DIR` | `fixtures` | Carpeta de datos de prueba |
| `TICKETFLOW_SEED_PASSWORD` | (vacía) | Contraseña de las cuentas de prueba. Sin ella no pueden iniciar sesión |
| `TICKETFLOW_TLS_CERT`, `TICKETFLOW_TLS_KEY` | (vacías) | Activan HTTPS |
| `TICKETFLOW_BCRYPT_COST` | `12` | Coste de bcrypt (mínimo 10) |
| `TICKETFLOW_TOKEN_TTL` | `1h` | Vida de tokens y sesiones |
| `TICKETFLOW_RECOVERY_TTL` | `15m` | Vida del código de recuperación |
| `TICKETFLOW_LOGIN_MAX_ATTEMPTS` | `5` | Intentos por correo y origen en cada ventana |
| `TICKETFLOW_RATE_WINDOW` | `15m` | Ventana del limitador |
| `TICKETFLOW_BASE_URL` | `http://localhost:8080` | Origen público para los enlaces de los correos. Cámbialo si cambias la dirección o activas TLS |
| `TICKETFLOW_INVITATION_TTL` | `72h` | Vida de una invitación |
| `TICKETFLOW_LOG_LEVEL` | `info` | `debug`, `info`, `warn` o `error` |
| `TICKETFLOW_EXPORT_MAX_ROWS` | `5000` | Filas máximas por exportación (hasta 20000) |
| `TICKETFLOW_EXPORT_MAX_BYTES` | `10485760` | Tamaño máximo de cada archivo generado (hasta 50 MiB) |

## Cuentas de prueba

| Correo | Rol | Organización |
|---|---|---|
| `admin@ticketflow.example` | Administrador global | — |
| `admin@acme.example` | Administrador de organización | Acme Soporte |
| `agente@acme.example` | Agente de soporte | Acme Soporte |
| `cliente@acme.example` | Cliente | Acme Soporte |
| `cliente@globex.example` | Cliente | Globex |

Las fixtures no contienen contraseñas ni hashes.

## Pruebas

```sh
go test ./...                                    # suite completa
go vet ./...                                     # análisis estático
go test -race ./...                              # detector de carreras (necesita CGO y un compilador de C)
go test -coverpkg=./internal/... -coverprofile=cover.out ./... && go tool cover -func=cover.out
```

Las pruebas no necesitan red ni un servidor en marcha: cada una crea su propia base de datos en
memoria y llama directamente al manejador HTTP. La comparación en tiempo constante se garantiza
usando `crypto/subtle`; las pruebas comprueban el comportamiento, no miden tiempos.

## Endpoints

### API REST (`/api/v1`)

Salvo las marcadas como "público", requieren `Authorization: Bearer <token>`. Los cuerpos van en
JSON (`Content-Type: application/json`) y los errores tienen la forma
`{"error":{"code":"...","message":"..."}}`.

"global" es el administrador global; "org", el administrador de esa organización; "soporte",
agente o cualquiera de los dos administradores.

| Método y ruta | Quién | Cuerpo o parámetros | Respuesta correcta |
|---|---|---|---|
| **Autenticación** | | | |
| `POST /auth/register` | público | `email`, `name`, `password` | `202`, igual exista o no el correo |
| `POST /auth/login` | público | `email`, `password` | `200` con `access_token`, `token_type`, `expires_at` |
| `POST /auth/logout` | cualquiera | — | `204` |
| `GET /auth/me` | cualquiera | — | `200` |
| `PATCH /auth/me` | cualquiera | `name` | `200` |
| `POST /auth/password-recovery` | público | `email` | `202`, igual exista o no el correo |
| `POST /auth/password-reset` | público | `email`, `code`, `password` | `200` |
| **Organizaciones** | | | |
| `POST /organizations` | global | `name` | `201` |
| `GET /organizations` | global | — | `200` |
| `GET /organizations/{orgID}` | global | — | `200` |
| `POST /organizations/{orgID}/deactivate` | global | — | `204` |
| **Usuarios e invitaciones** | | | |
| `GET /organizations/{orgID}/users` | global, org | — | `200` |
| `POST /organizations/{orgID}/invitations` | global, org | `email`, `role` | `201`, sin el token |
| `POST /invitations/accept` | público, con el enlace | `token`, `name`, `password` | `201` |
| `PUT /organizations/{orgID}/users/{userID}/role` | global, org | `role` | `200` |
| `POST /organizations/{orgID}/users/{userID}/deactivate` | global, org | — | `200` |
| `POST /organizations/{orgID}/users/{userID}/reactivate` | global, org | — | `200` |
| **Tickets** | | | |
| `POST /tickets` | cualquiera con organización, y global | `title`, `description`, `category`, `priority`, `tags`; `organization_id` (obligatorio para global) | `201` |
| `GET /tickets` | cualquiera | filtros, orden y paginación | `200` con `tickets`, `page`, `page_size`, `total` |
| `GET /tickets/stats` | cualquiera | — | `200` con `counts` por estado |
| `GET /tickets/{ticketID}` | según visibilidad | — | `200` |
| `PATCH /tickets/{ticketID}` | según visibilidad | `title`, `description`, `category`, `priority`, `tags` | `200` |
| `PUT /tickets/{ticketID}/status` | según permisos | `status` | `200` |
| `PUT /tickets/{ticketID}/assignee` | soporte | `assignee_id` (número o `null`) | `200` |
| `DELETE /tickets/{ticketID}` | global, org | — | `204` |
| **Informes y exportación** | | | |
| `GET /exports/tickets` | cualquiera | `format`, `name`, filtros y orden | archivo |
| `GET /reports/monthly` | soporte | `month` | `200` |
| `GET /reports/monthly/export` | soporte | `month`, `format`, `name` | archivo |
| **Auditoría y notificaciones** | | | |
| `GET /audit` | global, org | `action`, `actor_id`, `page`, `page_size` | `200` |
| `GET /notifications` | cualquiera | `page`, `page_size` | `200` |

```sh
curl -s localhost:8080/api/v1/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"cliente@acme.example","password":"elige-Una-Clave-larga-1"}'

curl -s -o resumen.zip "localhost:8080/api/v1/exports/tickets?format=zip&status=open&name=abiertos" \
  -H "Authorization: Bearer $TOKEN"
```

### Panel web

Usa una cookie de sesión. Los `POST` autenticados llevan además un token CSRF.

| Método y ruta | Quién | Función |
|---|---|---|
| `GET`, `POST /app/register` | público | Registro |
| `GET`, `POST /app/login` | público | Inicio de sesión |
| `GET`, `POST /app/recovery` | público | Pedir código de recuperación |
| `GET`, `POST /app/recovery/reset` | público | Fijar la nueva contraseña |
| `GET`, `POST /app/invitations/accept` | público, con el enlace | Aceptar una invitación |
| `GET /app`, `GET /app/` | cualquiera | Inicio |
| `POST /app/logout` | cualquiera | Cerrar sesión |
| `GET /app/users` | global, org | Elegir organización o ir a la propia |
| `GET /app/organizations/{orgID}/users` | global, org | Lista de usuarios e invitación |
| `POST /app/organizations/{orgID}/invitations` | global, org | Invitar |
| `GET`, `POST /app/tickets` | cualquiera | Lista con búsqueda y filtros; crear |
| `GET /app/tickets/new` | cualquiera | Formulario de alta |
| `GET`, `POST /app/tickets/{ticketID}` | según visibilidad | Ver y editar |
| `POST /app/tickets/{ticketID}/status` | según permisos | Cambiar estado |
| `POST /app/tickets/{ticketID}/assignee` | soporte | Asignar |
| `GET /app/export` | cualquiera | Formularios de exportación |
| `GET /app/export/tickets` | cualquiera | Descargar tickets |
| `GET /app/export/monthly` | soporte | Descargar el informe mensual |
| `GET /app/audit` | global, org | Auditoría |

Los estilos se sirven en `GET /static/`. El cambio de rol, la desactivación de usuarios, la gestión
de organizaciones, la eliminación de tickets y las notificaciones solo están en la API.

## Referencia funcional

### Roles y reglas

| Rol | Valor | Gestión |
|---|---|---|
| Administrador global | `global_admin` | Organizaciones y usuarios de todas ellas. Solo se crea desde las fixtures |
| Administrador de organización | `org_admin` | Usuarios de su organización |
| Agente de soporte | `agent` | Ninguna |
| Cliente | `client` | Ninguna |

- Solo se pueden conceder `org_admin`, `agent` y `client`.
- Nadie puede cambiar su propio rol ni desactivarse.
- Un usuario desactivado, o de una organización desactivada, pierde sus sesiones y no puede
  iniciar sesión ni recuperar la contraseña. Reactivarlo no restaura las sesiones.
- Perder el rol de administrador o la cuenta anula las invitaciones pendientes que se emitieron.
- El registro público crea clientes sin organización. Si se invita ese correo y su titular acepta,
  la cuenta se incorpora a la organización, con la nueva contraseña y sin las sesiones anteriores.
- Una cuenta que ya pertenece a otra organización no se puede mover.
- No existe reactivación de organizaciones (no se ha pedido).

### Tickets

Parámetros del listado, todos opcionales y combinables:

| Parámetro | Valor |
|---|---|
| `q` | Texto en título o descripción, sin distinguir mayúsculas (las tildes sí cuentan) |
| `status`, `priority`, `category`, `tag` | Coincidencia exacta |
| `assignee` | Identificador de usuario, o `none` |
| `created_from`, `created_to` | `AAAA-MM-DD` (UTC) o RFC 3339; ambos incluidos |
| `sort` | `id`, `organization_id`, `title`, `description`, `priority`, `status`, `category`, `creator_id`, `assignee_id`, `created_at`, `updated_at` |
| `dir` | `asc` o `desc`. Sin `sort` ni `dir`: los más recientes primero |
| `page`, `page_size` | Por defecto 1 y 20. `page_size` mayor que 100 se reduce a 100 |

`priority`: `low`, `medium` (por defecto), `high`, `urgent`. Se ordena por gravedad.
`status`: `open`, `in_progress`, `on_hold`, `resolved`, `closed`. Se ordena por fase.

| Campo | Límite |
|---|---|
| `title` | 3 a 200 caracteres, una línea |
| `description` | 1 a 5000 caracteres |
| `category` | 1 a 50 caracteres, en minúsculas |
| `tags` | Hasta 10, de 1 a 30 caracteres, sin comas, en minúsculas |

| Operación | Cliente | Agente | Admin. de organización | Admin. global |
|---|---|---|---|---|
| Ver y editar | los suyos | su organización | su organización | todos |
| Crear | sí | sí | sí | sí |
| Cambiar estado | cerrar, y reabrir resueltos o cerrados | cualquiera | cualquiera | cualquiera |
| Asignar | no | sí | sí | sí |
| Eliminar | no | no | sí | sí |

- Un ticket ajeno, inexistente o una operación que el rol no permite sobre un ticket responden `404`.
- Un cliente no puede editar un ticket cerrado (`409`); antes debe reabrirlo.
- Solo se puede asignar a un agente o administrador activo de la organización del ticket.
- Desactivar a un usuario, o convertirlo en cliente, libera sus tickets no cerrados.
- Una cuenta sin organización no puede crear tickets.

### Reportes y exportación

- `format` (obligatorio): `csv`, `pdf` o `zip` (un CSV y un PDF).
- `name`: de 1 a 64 letras sin tilde, números, `-` o `_`. La extensión la añade el servidor.
  Por defecto, `tickets-AAAAMMDD` o `informe-AAAA-MM`.
- `month`: `AAAA-MM` en UTC; por defecto, el mes actual.
- La exportación incluye **todos** los tickets que cumplen los filtros (ignora `page` y `page_size`).
  Si superan algún límite responde `422`; nunca recorta el resultado.
- Visibilidad: la misma que en el listado. El cliente solo exporta sus tickets.
- El CSV es UTF-8 con BOM y separado por comas. Usuarios y organización van como identificadores.
- El PDF resume título, estado, prioridad y fecha de creación; los títulos largos se recortan.

**Informe mensual:** por cada agente asignado, `opened` cuenta los tickets creados en el mes y
`closed` los que se cerraron en el mes. Se calcula con la asignación y el estado actuales: un
ticket reabierto deja de contar como cerrado y uno reasignado cuenta para el agente nuevo.

```sh
curl -s -o resumen.zip "localhost:8080/api/v1/exports/tickets?format=zip&status=open&name=abiertos" \
  -H "Authorization: Bearer $TOKEN"
```

### Auditoría

El administrador global ve todo; el de organización, lo relativo a la suya. Cada entrada tiene
usuario, fecha, acción, objeto y datos del cambio.

| Área | Acciones |
|---|---|
| Sesiones | `auth.login`, `auth.login_failed`, `auth.logout`, `auth.recovery_requested`, `auth.password_reset` |
| Usuarios | `user.register`, `user.profile_update`, `user.invite`, `user.invitation_accept`, `user.role_change`, `user.deactivate`, `user.reactivate` |
| Organizaciones | `organization.create`, `organization.deactivate` |
| Tickets | `ticket.create`, `ticket.update`, `ticket.status_change`, `ticket.assign`, `ticket.delete` |
| Exportaciones | `export.tickets`, `export.report` |

- Solo inserción: no hay rutas para modificar ni borrar, y la base de datos rechaza `UPDATE` y
  `DELETE` sobre la tabla mediante disparadores.
- Los correos se guardan enmascarados y de las descripciones solo consta que cambiaron.
- Una exportación que no pueda auditarse no se entrega. El resto de entradas se escribe justo
  después de la operación, no en la misma transacción; un fallo queda en el log.
- Las exportaciones se asocian a la organización de quien exporta: las del administrador global
  solo las ve él.

### Log de la aplicación

JSON, una línea por evento, en la salida de error. El saneado se aplica en un único punto
(`internal/logging`) a todos los mensajes y atributos: elimina saltos de línea y caracteres de
control, enmascara correos (`l***@example.com`) y oculta contraseñas, tokens, códigos, cookies y
cabeceras de autorización. No se registran cuerpos, cabeceras ni parámetros de las peticiones.

### Notificaciones

Cada usuario consulta solo las suyas.

| Evento | Destinatarios |
|---|---|
| Ticket asignado | el agente asignado |
| Cambio de estado | el creador y el agente asignado |
| Invitación | el correo invitado (y aviso en la aplicación si ya tiene cuenta) |

Quien hace el cambio no se notifica a sí mismo, ni se avisa a cuentas inactivas. Los correos solo
llevan el número del ticket, el estado y un enlace; nunca títulos, descripciones ni nombres. El de
invitación incluye únicamente el enlace de un solo uso.

### Correo

`mail.Sender` es la interfaz de envío. La única implementación guarda los mensajes en
memoria, así que **con la aplicación en marcha no hay forma de leer el código de
recuperación**: el flujo completo se verifica en las pruebas. No se ha añadido ningún
endpoint ni registro que exponga el buzón, porque permitiría tomar cualquier cuenta.
Ocurre lo mismo con los enlaces de invitación.

## Seguridad

| Control | Implementación |
|---|---|
| Contraseñas | bcrypt (con sal); nunca en claro ni en registros |
| Política de contraseñas | 12 caracteres a 72 bytes, 3 clases de caracteres, sin nombre ni correo, lista de claves comunes |
| Enumeración de cuentas | Respuestas idénticas en registro, login y recuperación; hash señuelo para igualar tiempos |
| Fuerza bruta | Límites por origen y correo (N), por origen (4N) y por correo (10N); también en registro y recuperación |
| Tokens | `crypto/rand`; solo se guarda su SHA-256; caducan; los de API y panel no son intercambiables |
| Códigos | 60 bits, un solo uso, caducan, 5 intentos, comparación en tiempo constante; uno nuevo anula el anterior |
| Cambio de contraseña | Revoca todas las sesiones del usuario |
| Cookies | `HttpOnly`, `Secure`, `SameSite=Strict` |
| CSRF | `http.CrossOriginProtection`, `SameSite` y, en formularios autenticados, token HMAC ligado a la sesión |
| Autorización | En la capa de servicios: sesión (401), rol (403) y pertenencia a la organización (404). En operaciones sobre un ticket concreto, la falta de permiso también es 404 |
| Inyección SQL | Solo consultas parametrizadas; `ORDER BY` se construye con constantes de una lista blanca |
| XSS | `html/template` escapa todo el contenido; CSP sin scripts |
| Exportaciones | Nombre validado por expresión regular; límites de filas y tamaño; no se ejecutan comandos ni se escribe en disco |
| Inyección de fórmulas | Apóstrofo ante `=`, `+`, `-`, `@` o tabulador al inicio de la celda o tras `;` y tabulador; saltos de línea convertidos en espacios |
| Asignación masiva | Un DTO por operación con los campos permitidos; los desconocidos se rechazan (400) |
| Invitaciones | `crypto/rand`, solo se guarda el SHA-256, un solo uso, caducan; una nueva anula la anterior; máximo 50 por administrador y ventana |
| Cabeceras | En todas las respuestas: CSP restrictiva, `nosniff`, `X-Frame-Options`, `Referrer-Policy`, `Permissions-Policy`, aislamiento de origen y `no-store` (salvo estáticos); HSTS con TLS |
| Registros | JSON saneado: sin secretos, correos enmascarados, sin caracteres de control |
| Errores | Mensajes genéricos al cliente; trazas y detalles solo en el log del servidor |

### Limitaciones conocidas

- El límite de intentos está en memoria: se reinicia con el proceso y no se comparte entre instancias.
- El límite por correo permite que un atacante con muchas IP bloquee temporalmente una cuenta ajena.
- No se lee `X-Forwarded-For`; detrás de un proxy inverso todos los clientes compartirían origen.
- El registro no verifica que el correo pertenezca a quien se registra.
- El token de invitación va en la URL: la aplicación no registra parámetros, pero un proxy
  intermedio podría hacerlo.
- La lista de usuarios no está paginada.
- La auditoría y las notificaciones viven en memoria: se pierden al reiniciar y crecen sin purga.
  Los inicios de sesión fallidos se auditan, acotados solo por el limitador de intentos.
- El PDF usa las fuentes estándar (cp1252): cubre el español, pero otros alfabetos o emojis salen como puntos.
- Las exportaciones se generan en memoria y no hay límite de exportaciones simultáneas.
- La búsqueda recorre los tickets sin índice de texto completo: suficiente para este tamaño.
- Dos ediciones simultáneas del mismo ticket no se detectan: prevalece la última en cada campo enviado.

## Arquitectura

```
cmd/ticketflow/       arranque y composición
internal/config/      variables de entorno
internal/database/    SQLite en memoria, esquema y carga de fixtures
internal/models/      entidades
internal/repositories/ consultas SQL
internal/services/    reglas de negocio y seguridad
internal/mail/        interfaz de correo
internal/export/      generación de CSV, PDF y ZIP
internal/logging/     log estructurado y saneado
internal/handlers/    API REST, panel web y middleware
internal/templates/   plantillas HTML y CSS (embebidas)
fixtures/             datos de prueba en JSON
```

## Dependencias

| Módulo | Motivo |
|---|---|
| `modernc.org/sqlite` | Driver SQLite sin CGO, exigido por la pila |
| `golang.org/x/crypto` | bcrypt, que no está en la biblioteca estándar |
| `codeberg.org/go-pdf/fpdf` | Generación de PDF en Go puro (sin CGO); la biblioteca estándar no la ofrece |

El resto de entradas de `go.mod` son dependencias indirectas del driver de SQLite.
