# Usuarios, roles y claves: el BOS manda, el POS aplica

**Estado: diseño confirmado por Ruben (3 dic 2026); implementación por etapas** (ver "Plan por PR"). Hoy el POS administra sus propios usuarios (`docs/PERFILES_Y_ACCESO.md`), que pasa a ser el *modo autónomo*.

## Principio
- El **BOS** es dueño de usuarios, roles, permisos (RBAC) y claves (PIN). Todo se define allá.
- El **POS** recibe lo que le toca a su estación, **lo aplica y lo hace cumplir** localmente (sin depender del enlace para cada acción).
- El PIN se **resetea en el BOS** y el usuario lo **cambia en el POS** si hace falta; el cambio sube al BOS.
- Los turnos ya traen `operador` (id de usuario del BOS) y el BOS pone el nombre al mostrar.

## Qué vive dónde
| Dato | Dueño | En el POS |
|---|---|---|
| Usuarios (alta, baja, nombre, activo) | BOS | copia de solo lectura, solo los de esa estación |
| Roles y sus permisos (RBAC) | BOS | llega como **perfiles** (rol → lista de permisos); el usuario solo tiene un perfil |
| Qué usuario puede entrar a qué estación | BOS | el BOS solo envía a cada estación sus usuarios |
| PIN: reset | BOS | llega como verificador (`pin_idx`), nunca el PIN |
| PIN: cambio | POS (el usuario) | sube al BOS como verificador nuevo |
| Catálogo de permisos (los códigos que existen) | el código (POS/app) | se publica en `contratos/permisos.md` para que el BOS arme los roles |
| Terminales (dispositivos de pista/caja/panel): alta, baja, clave | BOS | copia de solo lectura con el hash de la clave; el bloqueo por intentos fallidos sigue siendo local |
| Sesiones, bloqueo por intentos, auditoría de accesos | POS | local; la auditoría sube al BOS (fase posterior) |

## Permisos y roles
- Los permisos son códigos fijos (`venta.crear`, `turnos.asignar`, `huerfanas.resolver`, …). Los define el producto, no el BOS: cada código gobierna una función que existe en el POS. El BOS **combina** códigos en roles y asigna roles a usuarios (por estación si hace falta).
- Los **roles son únicos en toda la cadena** (un usuario tiene el mismo rol en todas las estaciones donde entra). **El permiso lo tiene el perfil, no el usuario**: el BOS envía los perfiles (`nombre`, `permisos[]`, `version`) y cada usuario trae el nombre de su perfil. Cambiar un perfil en el BOS cambia a todos sus usuarios en la siguiente petición. Perfil desconocido o dañado en el POS = sin permisos.
- Un código que el POS no conoce se ignora (permite versiones distintas entre BOS y POS). El POS informa al BOS la versión de su catálogo en cada sync.
- La jerarquía "nadie administra a un perfil igual o superior" pasa al BOS: es quien administra usuarios.

## La clave (PIN)
Problema: hoy el POS guarda `HMAC(secreto local, PIN)`; ese valor no sirve en otra estación ni en el BOS.
Propuesta:
- **Verificador común**: `pin_idx = HMAC-SHA256(secreto_de_la_cadena, PIN)`. El secreto es único para toda la cadena, lo genera el BOS y se entrega a cada estación al enrolarla (archivo `-host-secreto-pin-archivo`, junto a la clave de estación; nunca en línea de comandos ni en el repositorio). Así el inicio con solo PIN sigue siendo una búsqueda directa.
- **Reset en el BOS**: el BOS genera un PIN temporal, lo muestra **una sola vez** al administrador y envía solo `pin_idx` con `temporal: true` y `version` +1. El usuario está obligado a cambiarlo en su primer inicio (ya funciona así).
- **Cambio en el POS**: el POS valida formato, debilidad y unicidad local, guarda el nuevo `pin_idx` y lo envía al BOS con la `version` en que se basó. El BOS lo acepta si esa versión sigue vigente.
- **Regla de unicidad (obligatoria en el BOS)**: el PIN es de exactamente 4 dígitos y **identifica al operario dentro de la estación**, así que no puede haber dos usuarios activos con el mismo PIN en una misma estación. El BOS la valida (comparando `pin_idx`, que con el secreto de la cadena es igual para el mismo PIN) en tres puntos: al generar el PIN temporal de un alta o reset (elegir otro si choca), al aceptar un `cambios_pin` del POS (rechazar con `aceptado:false` si algún otro usuario activo de **cualquiera de las estaciones del usuario** ya tiene ese `pin_idx`) y al asignar a un usuario a otra estación (no debe chocar con los de allá). El POS ya la aplica localmente (índice único entre activos); el BOS cubre lo que el POS no ve.
- **Conflictos**: si el BOS ya reseteó mientras tanto (versión mayor), **gana el BOS** y el cambio del POS se descarta. Si el BOS rechaza el PIN nuevo (lo usa otro usuario que esa estación no ve), el POS marca el PIN como temporal y el usuario debe elegir otro.
- El **PIN nunca viaja ni se guarda en claro**. El PIN temporal solo existe en pantalla del BOS.
- Límite conocido (igual que hoy): 4 dígitos (10 000 combinaciones) se descubren por fuerza bruta quien tenga la base y el secreto. Defensa: bloqueo por terminal, terminal registrada, y la red del POS dentro de la estación.

## Sincronización (se agrega a `POST /v1/sync`; ver `contratos/sync-host.md`)
- BOS → POS: `usuarios` nuevos o cambiados desde `cursor_usuarios` (lista completa de campos, idempotente por `id` + `version`). Una baja es `activo: false`: el POS **cierra sus sesiones** de inmediato.
- POS → BOS: `cambios_pin` hasta que el BOS los confirme con `ack_pin` (al menos una vez, idempotente por `usuario_id` + `version`).
- Primera sincronización: sin usuarios no se entra. Ver "Arranque" abajo.

## Sin enlace al BOS
- El POS sigue operando con la **última copia** de usuarios, permisos y terminales, **sin límite de antigüedad** (decisión: la estación nunca debe pararse por un corte del enlace). Una baja o un reset en el BOS se aplica en cuanto vuelve el enlace (30 s por defecto); mientras tanto, un usuario dado de baja en el BOS puede seguir entrando. Es un riesgo aceptado.
- Un PIN cambiado en el POS sin enlace funciona localmente y sube cuando vuelva.

## Arranque
- **Modo autónomo** (sin `-host-url`): igual que hoy; `pos admin primer-gerente`, `pos admin nueva-terminal` y la administración local de usuarios y terminales.
- **Modo BOS** (con `-host-url`): la API local de usuarios y terminales (`POST/PATCH /v1/usuarios`, `/v1/terminales`, reinicio de PIN) responde 403 `GESTIONADO_POR_BOS`. Solo quedan locales el cambio del propio PIN (`POST /v1/sesion/pin`), el desbloqueo de una terminal por intentos fallidos y el **registro de la terminal con código de 6 dígitos** (`docs/REGISTRO_TERMINALES.md`: las terminales se crean en el BOS con IP y dispositivo; el POS genera la clave al registrar y solo sube su hash).
- Un POS nuevo en modo BOS **no deja entrar a nadie hasta su primera sincronización** con usuarios y terminales. No hay gerente de emergencia local (decisión).
- Los usuarios y terminales locales previos se **desactivan** al primer sync exitoso: no debe quedar una puerta trasera fuera del BOS.

## Migración desde el POS actual
Se agrega `origen` (`local` | `bos`) y `version` a `usuarios`, los permisos pasan de la tabla fija `Perfil → []Permiso` a la tabla `perfiles` (nombre, permisos, version, origen); el modo autónomo la siembra con los tres perfiles de fábrica y nunca pisa un perfil ya guardado y el índice del PIN usa el secreto de la cadena cuando el POS está en modo BOS (los PIN locales existentes dejan de valer: el BOS los resetea).

## Plan por PR
1. Este documento + contrato (`sync-host.md`, `permisos.md`) — hecho.
2. POS: tabla `perfiles` (permisos por perfil; fábrica en modo autónomo) sin cambiar el comportamiento.
3. POS: usuarios y perfiles sincronizados desde el BOS, modo BOS, bajas cierran sesiones — **hecho** (`acceso.AplicarDirectorio`, cliente de sync, simulador del host). Con `-host-url` el POS entra en modo BOS: crear/editar usuarios, reset de PIN y `primer-gerente` responden 403 `GESTIONADO_POR_BOS`; al primer directorio recibido se desactivan los usuarios locales y se cierran sus sesiones. Un usuario rechazado (nombre o PIN repetido, sin PIN) no frena a los demás: se registra y se avisa al host en `directorio_rechazos`. Pendiente de etapas 4–5: el PIN sigue verificándose con el secreto local (el `pin.idx` que manda el BOS debe calcularse igual hasta tener secreto de la cadena) y las terminales siguen siendo locales.
4. POS: PIN común, cambio sube con versión, conflictos.
5. POS: terminales sincronizadas desde el BOS — **hecho** (`acceso.AplicarTerminales`; en modo BOS crear/activar terminal da 403 `GESTIONADO_POR_BOS`, el desbloqueo por intentos sigue local; al primer `cursor_terminales` se desactivan las terminales locales y se cierran sus sesiones). `pos admin nueva-terminal` sigue existiendo para el modo autónomo (acceso físico a la base).
6. Simulador del host: alta de usuarios/roles/terminales y reset de PIN (para probar todo lo anterior).
7. Auditoría de accesos hacia el BOS — **hecho** (`acceso.Auditoria`, `auditoria`/`ack_auditoria` en `/v1/sync`, por lotes de 200 con reenvío hasta el ack; el simulador la guarda sin duplicar y la muestra en `/admin/estado`).

## Decisiones (Ruben, 3 dic 2026)
1. PIN común con el secreto de la cadena: **sí**.
2. Terminales registradas por el BOS: **sí**.
3. Límite de antigüedad de la copia sin enlace: **no**.
4. Roles: **únicos** en toda la cadena.
5. Gerente de emergencia local: **no**.
