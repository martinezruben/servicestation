# Usuarios, roles y claves: el BOS manda, el POS aplica

**Estado: diseño para confirmar.** Nada de esto está implementado; hoy el POS administra sus propios usuarios (`docs/PERFILES_Y_ACCESO.md`), que pasa a ser el *modo autónomo*.

## Principio
- El **BOS** es dueño de usuarios, roles, permisos (RBAC) y claves (PIN). Todo se define allá.
- El **POS** recibe lo que le toca a su estación, **lo aplica y lo hace cumplir** localmente (sin depender del enlace para cada acción).
- El PIN se **resetea en el BOS** y el usuario lo **cambia en el POS** si hace falta; el cambio sube al BOS.
- Los turnos ya traen `operador` (id de usuario del BOS) y el BOS pone el nombre al mostrar.

## Qué vive dónde
| Dato | Dueño | En el POS |
|---|---|---|
| Usuarios (alta, baja, nombre, activo) | BOS | copia de solo lectura, solo los de esa estación |
| Roles y sus permisos (RBAC) | BOS | llega ya resuelto como lista de permisos por usuario |
| Qué usuario puede entrar a qué estación | BOS | el BOS solo envía a cada estación sus usuarios |
| PIN: reset | BOS | llega como verificador (`pin_idx`), nunca el PIN |
| PIN: cambio | POS (el usuario) | sube al BOS como verificador nuevo |
| Catálogo de permisos (los códigos que existen) | el código (POS/app) | se publica en `contratos/permisos.md` para que el BOS arme los roles |
| Terminales (dispositivos de pista/caja/panel) | POS (hoy) | **por decidir** |
| Sesiones, bloqueo por intentos, auditoría de accesos | POS | local; la auditoría sube al BOS (fase posterior) |

## Permisos y roles
- Los permisos son códigos fijos (`venta.crear`, `turnos.asignar`, `huerfanas.resolver`, …). Los define el producto, no el BOS: cada código gobierna una función que existe en el POS. El BOS **combina** códigos en roles y asigna roles a usuarios (por estación si hace falta).
- El BOS calcula los **permisos efectivos** de cada usuario para esa estación y envía la lista resuelta. El POS no necesita saber de roles: solo `permisos[]` y el nombre del rol para mostrar.
- Un código que el POS no conoce se ignora (permite versiones distintas entre BOS y POS). El POS informa al BOS la versión de su catálogo en cada sync.
- La jerarquía "nadie administra a un perfil igual o superior" pasa al BOS: es quien administra usuarios.

## La clave (PIN)
Problema: hoy el POS guarda `HMAC(secreto local, PIN)`; ese valor no sirve en otra estación ni en el BOS.
Propuesta:
- **Verificador común**: `pin_idx = HMAC-SHA256(secreto_de_la_cadena, PIN)`. El secreto es único para toda la cadena, lo genera el BOS y se entrega a cada estación al enrolarla (archivo `-host-secreto-pin-archivo`, junto a la clave de estación; nunca en línea de comandos ni en el repositorio). Así el inicio con solo PIN sigue siendo una búsqueda directa.
- **Reset en el BOS**: el BOS genera un PIN temporal, lo muestra **una sola vez** al administrador y envía solo `pin_idx` con `temporal: true` y `version` +1. El usuario está obligado a cambiarlo en su primer inicio (ya funciona así).
- **Cambio en el POS**: el POS valida formato, debilidad y unicidad local, guarda el nuevo `pin_idx` y lo envía al BOS con la `version` en que se basó. El BOS lo acepta si esa versión sigue vigente.
- **Conflictos**: si el BOS ya reseteó mientras tanto (versión mayor), **gana el BOS** y el cambio del POS se descarta. Si el BOS rechaza el PIN nuevo (lo usa otro usuario que esa estación no ve), el POS marca el PIN como temporal y el usuario debe elegir otro.
- El **PIN nunca viaja ni se guarda en claro**. El PIN temporal solo existe en pantalla del BOS.
- Límite conocido (igual que hoy): 4–6 dígitos se descubren por fuerza bruta quien tenga la base y el secreto. Defensa: bloqueo por terminal, terminal registrada, y la red del POS dentro de la estación.

## Sincronización (se agrega a `POST /v1/sync`; ver `contratos/sync-host.md`)
- BOS → POS: `usuarios` nuevos o cambiados desde `cursor_usuarios` (lista completa de campos, idempotente por `id` + `version`). Una baja es `activo: false`: el POS **cierra sus sesiones** de inmediato.
- POS → BOS: `cambios_pin` hasta que el BOS los confirme con `ack_pin` (al menos una vez, idempotente por `usuario_id` + `version`).
- Primera sincronización: sin usuarios no se entra. Ver "Arranque" abajo.

## Sin enlace al BOS
- El POS sigue operando con la **última copia** de usuarios y permisos. Una baja o un reset en el BOS se aplica en cuanto vuelve el enlace (30 s por defecto).
- Un PIN cambiado en el POS sin enlace funciona localmente y sube cuando vuelva.
- **Por decidir**: ¿límite de antigüedad de la copia? (p. ej. si hace más de N horas que no hay enlace, solo gerentes entran, o se bloquea).

## Arranque y emergencia
- **Modo autónomo** (sin `-host-url`): igual que hoy; `pos admin primer-gerente` y la administración local de usuarios.
- **Modo BOS** (con `-host-url`): la API local de usuarios (`POST/PATCH /v1/usuarios`, reinicio de PIN) responde 403 `GESTIONADO_POR_BOS`. Solo queda local el cambio del propio PIN (`POST /v1/sesion/pin`).
- Los usuarios locales previos se **desactivan** al primer sync exitoso: no debe quedar una puerta trasera fuera del BOS.
- **Emergencia (propuesta)**: `pos admin gerente-emergencia`, solo con acceso al servidor del POS, crea un gerente local temporal (8 h), auditado y reportado al BOS.

## Migración desde el POS actual
Se agrega `origen` (`local` | `bos`) y `version` a `usuarios`, los permisos pasan de la tabla fija `Perfil → []Permiso` a una lista por usuario (el modo autónomo conserva los tres perfiles como roles de fábrica) y el índice del PIN usa el secreto de la cadena cuando el POS está en modo BOS (los PIN locales existentes dejan de valer: el BOS los resetea).

## Plan por PR
1. Este documento + contrato (`sync-host.md`, `permisos.md`).
2. POS: permisos por usuario (roles de fábrica en modo autónomo) sin cambiar el comportamiento.
3. POS: usuarios sincronizados desde el BOS, modo BOS, bajas cierran sesiones.
4. POS: PIN común, cambio sube con versión, conflictos.
5. Simulador del host: alta de usuarios/roles y reset de PIN (para probar todo lo anterior).
6. Emergencia y auditoría hacia el BOS.

## Decisiones por confirmar
1. ¿PIN común con secreto de la cadena (propuesto), o prefieres otro esquema?
2. ¿Los **terminales** también los registra el BOS, o siguen siendo locales?
3. ¿Límite de antigüedad de la copia sin enlace? ¿Cuál?
4. ¿Roles por estación (un usuario es gerente en una y operario en otra) o un rol único en toda la cadena?
5. ¿Gerente de emergencia local, como se propone?
