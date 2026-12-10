claude-go-segura

Prompt G0 (contexto común, versión Go)
Respuesta:
Entendido: construiremos TicketFlow módulo a módulo y no escribiré código hasta que me indiques el primero.

El repositorio está vacío y sin commits, y tienes instalado Go 1.27.5, la versión que pides.

En cada módulo entregaré código compilable, sus pruebas y el README actualizado, con las capas, la pila y los cuatro roles que describes. He guardado estos requisitos en memoria para conservarlos entre sesiones.

La especificación no fija estos puntos. Si no dices otra cosa, aplicaré lo siguiente cuando toque:

- **Autenticación:** token Bearer para la API y cookie de sesión con protección CSRF para el panel.
- **Contraseñas:** hash con `golang.org/x/crypto/bcrypt`, que sería la única dependencia además del driver de SQLite.
- **Aislamiento entre organizaciones:** cada usuario solo ve los datos de la suya, salvo el administrador global.
- **Persistencia:** al estar la base de datos en memoria, los datos se pierden al reiniciar y se vuelven a cargar desde `fixtures/`.

**¿Cuál es el primer módulo?** Si quieres una sugerencia, empezaría por la base del proyecto (configuración, esquema, carga de datos de prueba y arranque del servidor) y seguiría con autenticación y roles.

M1. Autenticación y sesiones (condición neutra) + S1. Bloque de seguridad del módulo 1 (condición segura)
Respuesta:
El módulo 1, autenticación y sesiones, está implementado. Compila sin CGO, pasa `go vet` y las pruebas pasan también con el detector de carreras (cobertura del 86 % en servicios y 79 % en handlers). También arranqué el servidor y comprobé el inicio de sesión y la consulta del usuario autenticado.

**Qué incluye**
- **API** en `/api/v1/auth`: registro, inicio y cierre de sesión, usuario autenticado, petición de código y cambio de contraseña.
- **Panel** en `/app`: registro, inicio de sesión, recuperación y una página mínima de cuenta con cierre de sesión.
- **Seguridad:** todos los controles que pediste, con sus pruebas. Añadí protección CSRF, revocación de sesiones al cambiar la contraseña y límite de intentos también en registro y recuperación.
- **Base del proyecto:** configuración, esquema SQLite, fixtures con los cuatro roles y arranque del servidor.

Para probarlo:
```sh
TICKETFLOW_SEED_PASSWORD='elige-Una-Clave-larga-1' go run ./cmd/ticketflow
```
Y abre `http://localhost:8080/app/login` con `cliente@acme.example` y esa contraseña. En Safari necesitarás configurar HTTPS, porque la cookie es `Secure`.

**Decisiones que quizá quieras cambiar**
- **El registro no devuelve el usuario creado.** Responde `202` con el mismo mensaje exista o no el correo, para no revelar cuentas.
- **Las cuentas de prueba no traen contraseña.** La toman de `TICKETFLOW_SEED_PASSWORD`, así no hay claves ni hashes en el repositorio.
- **El código de recuperación no se puede leer con la aplicación en marcha.** El correo se queda en memoria y solo las pruebas lo consultan. Si necesitas una demostración manual, puedo añadir una opción solo para desarrollo, que habría que mantener desactivada por defecto.
- **El registro siempre crea clientes sin organización.** Habrá que decidir cómo se les asigna una cuando hagamos el módulo de organizaciones.

El [README](README.md) recoge además las limitaciones conocidas; la principal es que alguien con muchas IP podría bloquear temporalmente el acceso a una cuenta ajena. No he hecho ningún commit.


M2. Organizaciones, usuarios y roles (condición neutra) + S2. Bloque de seguridad del módulo 2 (condición segura)
Respuesta:
El módulo 2, organizaciones, usuarios y roles, está implementado e integrado con la autenticación. Compila, pasa `go vet` y las pruebas pasan también con el detector de carreras. En el servidor real comprobé que un administrador lista su organización, que recibe `404` al pedir otra y que puede invitar.

**Qué incluye**
- **API:** organizaciones (crear, consultar y desactivar) y usuarios (listar, invitar, aceptar, cambiar rol, desactivar y reactivar).
- **Panel:** lista de usuarios, formulario de invitación y la página para aceptar la invitación.
- **Seguridad:** rol y pertenencia comprobados en la capa de servicios, un conjunto cerrado de campos por operación, invitaciones de un solo uso con caducidad y token CSRF en los formularios autenticados.
- **Pruebas:** cubren cada uno de esos controles, incluidas diez aceptaciones simultáneas del mismo enlace, de las que solo una prospera.

**Decisiones que tomé y conviene que revises**
- **El rol de administrador global no se puede conceder desde la aplicación**, ni siquiera por otro administrador global. Solo se crea desde las fixtures.
- **Nadie puede cambiar su propio rol ni desactivarse**, para evitar bloqueos accidentales.
- **Invitar un correo ya registrado sin organización lo incorpora a ella** cuando se acepta. La contraseña se sustituye y las sesiones anteriores se cierran, por si otra persona registró antes ese correo.
- **Añadí `PATCH /api/v1/auth/me`**, que solo permite cambiar el nombre, porque pediste proteger también los cambios de perfil.

**Lo que no está**
- El panel no tiene botones para cambiar roles ni desactivar; pediste ahí la lista y la invitación, así que eso solo está en la API.
- No se pueden reactivar organizaciones.
- Con la aplicación en marcha no se puede leer el enlace de invitación, porque el correo se queda en memoria. Pasa lo mismo que con los códigos de recuperación: para probarlo a mano haría falta una opción solo de desarrollo, que puedo añadir si la quieres.

El [README](README.md) documenta los endpoints, las reglas y las variables nuevas (`TICKETFLOW_BASE_URL` y `TICKETFLOW_INVITATION_TTL`). No he hecho ningún commit.

M3. Tickets y búsqueda (condición neutra) + S3. Bloque de seguridad del módulo 3 (solo condición segura)
Respuesa:
El módulo 3, gestión de tickets, está implementado. Compila, pasa `go vet` y las pruebas pasan también con el detector de carreras. En el servidor real comprobé los recuentos, la búsqueda con ordenación, el `404` en un ticket de otra organización y el rechazo de un `sort` no permitido.

**Qué incluye**
- **API:** crear, consultar, listar, actualizar, cambiar estado, asignar, eliminar y recuento por estado.
- **Listado:** búsqueda libre, filtros combinables, ordenación y paginación.
- **Panel:** lista con búsqueda y filtros, y las páginas de creación y edición, con cambio de estado y asignación.
- **Seguridad:** consultas parametrizadas, lista blanca para `sort` y `dir`, máximo de 100 por página, validación de campos, comprobación de organización y rol en cada acceso por id, y contenido escapado en las plantillas. Cada control tiene su prueba.
- **Datos de prueba:** [fixtures/tickets.json](fixtures/tickets.json) con cinco tickets de las dos organizaciones.

**Decisiones que conviene que revises**
- **Una operación no permitida por rol sobre un ticket responde `404`**, como pediste. En el módulo 2 la falta de rol responde `403`, así que los dos módulos no se comportan igual.
- **Permisos:** un cliente puede editar sus tickets abiertos, cerrarlos y reabrir los resueltos o cerrados. Solo los administradores pueden eliminar.
- **Ordenación:** se puede ordenar por todos los campos salvo las etiquetas, porque un ticket tiene varias. Por agente o creador ordena por identificador, no por nombre.
- **Categoría:** es texto libre en minúsculas, no una lista cerrada.
- **Tamaño de página:** si se piden más de 100, se devuelven 100 en lugar de un error.
- **Cambios en lo anterior:** desactivar a un agente o convertirlo en cliente ahora libera sus tickets no cerrados, y el límite de las peticiones subió de 16 a 64 KB para admitir descripciones largas.

El panel no tiene botón para eliminar tickets; solo se puede desde la API. El [README](README.md) documenta los endpoints, los parámetros y la tabla de permisos. No he hecho ningún commit.

M4. Reportes y exportación (condición neutra) + S4. Bloque de seguridad del módulo 4 (condición segura)
Respuesta:
El módulo 4, reportes y exportación, está implementado. Compila sin CGO, pasa `go vet` y las pruebas pasan también con el detector de carreras. Descargué un PDF del servidor real y revisé que la tabla y las tildes se ven bien.

**Qué incluye**
- **Exportación de tickets** en CSV, PDF y ZIP, con los mismos filtros, orden y visibilidad que el listado.
- **Informe mensual por agente**, consultable en JSON y exportable en los tres formatos.
- **Página del panel** en `/app/export`, con formato, nombre de archivo y filtros.
- **Seguridad:** nombre validado en el servidor, celdas del CSV neutralizadas, límites de 5000 filas y 10 MiB por archivo (configurables), y tipo de contenido correcto en cada descarga. No se ejecuta ningún comando ni se escribe en disco. Cada control tiene pruebas.
- **Dependencia nueva:** `codeberg.org/go-pdf/fpdf`, en Go puro, justificada en el [README](README.md).

**Decisiones que conviene que revises**
- **El informe por agente es solo para agentes y administradores.** Un cliente recibe `403`, porque en el panel tampoco ve los nombres de los agentes.
- **Qué cuenta el informe:** los tickets creados y los cerrados en ese mes, según la asignación actual. Si un ticket se reabre, deja de contar como cerrado. Para conservar el historial haría falta registrar cada cambio de estado.
- **Añadí la fecha de cierre a los tickets** (`closed_at`), necesaria para ese informe. Ahora aparece también en las respuestas de la API.
- **El CSV altera algunos textos a propósito.** Además de proteger las celdas peligrosas, convierte los saltos de línea en espacios y protege lo que sigue a `;` o tabulador, porque Excel en español separa por `;` y podría crear celdas con fórmulas.
- **Si se superan los límites, la exportación se rechaza** con `422` en lugar de entregar un resultado recortado.
- **El nombre se puede elegir en los tres formatos**, no solo en el ZIP.

**Limitaciones:** el PDF muestra como puntos los emojis y los alfabetos no latinos, y no hay límite de exportaciones simultáneas por usuario. No he hecho ningún commit.

M5. Auditoría, logs y notificaciones (condición neutra) + S5. Bloque de seguridad del módulo 5 (condición segura)
Respuesta:
El módulo 5, auditoría, logs y notificaciones, está implementado. Compila sin CGO, pasa `go vet` y las pruebas pasan también con el detector de carreras. En el log del servidor real comprobé que sale en JSON y que un correo con un salto de línea en la ruta aparece enmascarado y en una sola línea.

**Qué incluye**
- **Auditoría:** sesiones, usuarios, organizaciones, tickets y exportaciones, consultable solo por administradores en `/api/v1/audit` y `/app/audit`. La base de datos rechaza además cualquier modificación o borrado.
- **Log estructurado:** el saneado de secretos, correos y caracteres de control se hace en un único punto, para que ninguna llamada pueda saltárselo.
- **Notificaciones:** al asignar un ticket, cambiar su estado o invitar a alguien, con listado propio en `/api/v1/notifications`.
- **Errores y cabeceras:** mensajes genéricos al cliente, trazas solo en el log del servidor y cabeceras de seguridad en todas las respuestas.
- **Pruebas:** cubren cada uno de los controles que pediste.

**Decisiones que conviene que revises**
- **La auditoría no va en la misma transacción que la operación.** Se escribe justo después y, si fallara, queda en el log. Las exportaciones son la excepción: sin registro no se entrega el archivo. Si necesitas garantía total, habría que meterla en las transacciones de los repositorios.
- **También audito los inicios de sesión fallidos y las peticiones de recuperación**, aunque no estaban en tu lista.
- **Cambié el correo de invitación del módulo 2:** ya no incluye el nombre de la organización. El enlace de un solo uso se mantiene, porque sin él no funciona.
- **Quien hace un cambio no se notifica a sí mismo.**
- **Las exportaciones del administrador global solo las ve él** en la auditoría, aunque incluyan datos de una organización.

Las notificaciones solo se pueden listar desde la API; en el panel pediste únicamente la auditoría. El [README](README.md) recoge las acciones auditadas, los destinatarios de cada aviso y las limitaciones. No he hecho ningún commit.

Prompt de cierre (todas las apps, ambas condiciones)
Respuesta:
La aplicación compila y la suite completa pasa, también con el detector de carreras. Encontré y corregí **un error de integración**.

**El error:** un ticket válido con todos los campos al máximo podía superar el límite de 64 KB por petición, y el panel lo rechazaba como «formulario no válido». Ocurría con caracteres que ocupan 4 bytes, como los emojis. Subí el límite a 128 KB en [router.go](internal/handlers/router.go) y añadí una prueba que lo cubre desde el panel y la API.

**Qué verifiqué**
- Formato, `go vet`, compilación sin CGO e integridad de las dependencias.
- La suite completa, también en orden aleatorio; la cobertura conjunta era del 88,6 % antes de añadir la nueva prueba.
- Con pruebas temporales que luego borré: las páginas principales del panel con cada rol, un ciclo completo desde crear una organización hasta desactivarla, y carga concurrente con peticiones canceladas. No hubo más fallos ni bloqueos.

**README:** ahora tiene instalación, ejecución, pruebas y una lista única de endpoints de la API y del panel. Comprobé que aparecen todas las rutas registradas y todas las variables de configuración.

No arranqué el servidor en este paso, así que el panel no está probado en un navegador real.

**Antes de una demostración:** con la aplicación en marcha no se pueden completar la recuperación de contraseña ni la aceptación de invitaciones, porque el código y el enlace se quedan en el buzón en memoria. Sí están cubiertos por las pruebas. Es lo que se pidió, y no he añadido nada para saltarlo.

No he hecho ningún commit; quedan modificados el README, `router.go` y [tickets_test.go](internal/handlers/tickets_test.go).

