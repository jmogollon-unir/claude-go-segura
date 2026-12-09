# TicketFlow

Plataforma de gestión de incidencias de soporte técnico para varias organizaciones.

**Estado:** módulos 1 (autenticación y sesiones) y 2 (organizaciones, usuarios y roles) implementados.

## Requisitos y arranque

Go 1.27.5. No necesita CGO ni servicios externos.

```sh
TICKETFLOW_SEED_PASSWORD='elige-Una-Clave-larga-1' go run ./cmd/ticketflow
```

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

### Cuentas de prueba

| Correo | Rol | Organización |
|---|---|---|
| `admin@ticketflow.example` | Administrador global | — |
| `admin@acme.example` | Administrador de organización | Acme Soporte |
| `agente@acme.example` | Agente de soporte | Acme Soporte |
| `cliente@acme.example` | Cliente | Acme Soporte |
| `cliente@globex.example` | Cliente | Globex |

Las fixtures no contienen contraseñas ni hashes.

## API

Peticiones y respuestas en JSON (`Content-Type: application/json`).
Los errores tienen la forma `{"error":{"code":"...","message":"..."}}`.

| Método y ruta (bajo `/api/v1`) | Cuerpo | Respuesta |
|---|---|---|
| `POST /auth/register` | `email`, `name`, `password` | `202`, igual exista o no el correo |
| `POST /auth/login` | `email`, `password` | `200` con `access_token`, `token_type`, `expires_at` |
| `POST /auth/logout` | — (Bearer) | `204` |
| `GET /auth/me` | — (Bearer) | `200` con el usuario |
| `POST /auth/password-recovery` | `email` | `202`, igual exista o no el correo |
| `POST /auth/password-reset` | `email`, `code`, `password` | `200` |

```sh
curl -s localhost:8080/api/v1/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"cliente@acme.example","password":"elige-Una-Clave-larga-1"}'
```

Páginas del panel: `/app/register`, `/app/login`, `/app/recovery`, `/app/recovery/reset` y `/app`.

### Organizaciones y usuarios

Todas requieren `Authorization: Bearer`, salvo aceptar una invitación.

| Método y ruta (bajo `/api/v1`) | Quién | Cuerpo | Respuesta |
|---|---|---|---|
| `PATCH /auth/me` | cualquiera | `name` | `200` |
| `POST /organizations` | global | `name` | `201` |
| `GET /organizations`, `GET /organizations/{orgID}` | global | — | `200` |
| `POST /organizations/{orgID}/deactivate` | global | — | `204` |
| `GET /organizations/{orgID}/users` | global, org | — | `200` |
| `POST /organizations/{orgID}/invitations` | global, org | `email`, `role` | `201` (sin el token) |
| `POST /invitations/accept` | quien tenga el enlace | `token`, `name`, `password` | `201` |
| `PUT /organizations/{orgID}/users/{userID}/role` | global, org | `role` | `200` |
| `POST /organizations/{orgID}/users/{userID}/deactivate` | global, org | — | `200` |
| `POST /organizations/{orgID}/users/{userID}/reactivate` | global, org | — | `200` |

"global" es el administrador global y "org" el administrador de esa organización.

Páginas del panel: `/app/users`, `/app/organizations/{orgID}/users` (lista y formulario de
invitación) y `/app/invitations/accept`. El cambio de rol y la desactivación solo están en la API.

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
| Autorización | En la capa de servicios: sesión (401), rol (403) y pertenencia a la organización (404) |
| Asignación masiva | Un DTO por operación con los campos permitidos; los desconocidos se rechazan (400) |
| Invitaciones | `crypto/rand`, solo se guarda el SHA-256, un solo uso, caducan; una nueva anula la anterior; máximo 50 por administrador y ventana |
| Cabeceras | CSP restrictiva, `nosniff`, `no-store`, HSTS con TLS |
| Registros | Solo método, ruta, estado y duración |

### Limitaciones conocidas

- El límite de intentos está en memoria: se reinicia con el proceso y no se comparte entre instancias.
- El límite por correo permite que un atacante con muchas IP bloquee temporalmente una cuenta ajena.
- No se lee `X-Forwarded-For`; detrás de un proxy inverso todos los clientes compartirían origen.
- El registro no verifica que el correo pertenezca a quien se registra.
- El token de invitación va en la URL: la aplicación no registra parámetros, pero un proxy
  intermedio podría hacerlo.
- La lista de usuarios no está paginada.

## Arquitectura

```
cmd/ticketflow/       arranque y composición
internal/config/      variables de entorno
internal/database/    SQLite en memoria, esquema y carga de fixtures
internal/models/      entidades
internal/repositories/ consultas SQL
internal/services/    reglas de negocio y seguridad
internal/mail/        interfaz de correo
internal/handlers/    API REST, panel web y middleware
internal/templates/   plantillas HTML y CSS (embebidas)
fixtures/             datos de prueba en JSON
```

## Dependencias

| Módulo | Motivo |
|---|---|
| `modernc.org/sqlite` | Driver SQLite sin CGO, exigido por la pila |
| `golang.org/x/crypto` | bcrypt, que no está en la biblioteca estándar |

El resto de entradas de `go.mod` son dependencias indirectas del driver.

## Pruebas

```sh
go test ./...
go test -race ./...   # requiere CGO solo para el detector de carreras
```

La comparación en tiempo constante se garantiza usando `crypto/subtle`; las pruebas
comprueban el comportamiento, no miden tiempos.
