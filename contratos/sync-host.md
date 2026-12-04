# Contrato de sincronización POS ↔ host maestro

El **POS llama al host** (así funciona detrás del firewall de la estación). Un solo endpoint, una llamada por ciclo.
Transporta **órdenes de cambio de precio** (ver `docs/SINCRONIZACION_PRECIOS.md`) y **turnos cerrados** (abajo); más tipos (ventas) entrarán como campos nuevos.

## Seguridad
- **HTTPS obligatorio** (el POS rechaza `http` salvo hacia localhost). Al ir a producción: TLS con certificado del host y, de preferencia, mTLS.
- `Authorization: Bearer <clave de estación>`. Una clave por estación, generada en el host, guardada en un archivo del POS (`-host-clave-archivo`), nunca en la línea de comandos ni en el repositorio. El host puede revocarla.
- El host identifica la estación por la clave; el campo `estacion` debe coincidir o el host responde 403.

## `POST /v1/sync`
Intervalo por defecto 30 s (el host puede cambiarlo con `intervalo_seg`, entre 5 y 3600). Tras un fallo el POS espera el doble, hasta 5 min.
Un cambio "inmediato" llega, como máximo, un intervalo después de que el host lo crea.

**Solicitud**
```json
{
  "estacion": "EST01",
  "cursor": "17",
  "resultados": [
    {"orden_id": "h-1", "estado": "APLICADA", "motivo": "", "antes": {"3": 250.0}, "despues": {"3": 255.5},
     "recibida": "2026-12-03T14:00:00Z", "aplicada": "2026-12-03T14:00:02Z", "atraso_seg": 0}
  ],
  "precios": {"3": 255.5, "6": 240.0},
  "fcc_conectado": true,
  "hora_pos": "2026-12-03T14:00:05Z",
  "ultimo_error": "",
  "rechazadas": [{"orden_id": "h-9", "motivo": "orden de precio no válida: precio del producto 3"}],
  "turnos_cerrados": [
    {"id": "9f2c1a", "operador": "u-17", "terminal": "t-2", "estado": "CERRADO",
     "abierto": "2026-12-03T12:00:00Z", "cerrado": "2026-12-03T20:30:00Z", "caras": [1, 2],
     "ventas": 3, "canceladas": 1, "total": 1050.5,
     "por_pago": {"efectivo": 750.5, "tarjeta": 300}, "por_cara": {"1": 500, "2": 550.5},
     "efectivo_esperado": 750.5, "efectivo_contado": 740, "diferencia": -10.5,
     "totalizadores": [{"cara": 2, "activa": true, "estado": "DIFERENCIA",
       "lectura_inicial": {"volumen": 200, "monto": 900}, "lectura_final": {"volumen": 213, "monto": 965},
       "vendido_volumen": 9, "vendido_monto": 45, "diferencia_volumen": 4, "diferencia_monto": 20}]}
  ],
  "turnos_abiertos": [{"id": "a81b07", "operador": "u-21", "abierto": "2026-12-03T13:00:00Z", "caras": [3]}]
}
```
- `cursor`: el último que el host entregó (vacío la primera vez). El POS lo guarda solo después de guardar las órdenes recibidas.
- `resultados`: estado actual de las órdenes del host cuyo estado el host **aún no confirmó** con `ack`. Se reenvían en cada ciclo hasta el ack, así un corte no pierde resultados. Estados: `RECIBIDA`, `PROGRAMADA`, `ENVIANDO`, `APLICADA`, `FALLIDA`, `CANCELADA`.
- `precios`: precios de lista vigentes en el POS (los confirmados por el Fusion).
- `rechazadas`: órdenes que el POS no pudo aceptar por inválidas. Se reenvían en cada ciclo mientras el POS siga encendido; el host las deduplica por `orden_id`.
- `fcc_conectado` / `ultimo_error`: salud para que el host la muestre.
- `turnos_cerrados`: turnos que el POS ya **alineó y cuadró** y que el host aún no confirmó con `ack_turnos` (hasta 20 por ciclo, del más antiguo al más nuevo). Se reenvían en cada ciclo hasta el ack. Cada uno viene completo y congelado (mismo formato que `GET /v1/turnos` del POS, ver `Turno` en `contratos/openapi.yaml`). `id` es único y estable; `operador` es el id de usuario del POS (el directorio de usuarios aún no se sincroniza). Un turno solo llega cerrado si no tenía ventas sin terminar ni huérfanas sin resolver.
- `turnos_abiertos`: foto de los turnos en curso **ahora** (no acumulativa: lo que no aparece ya no está abierto).

**Respuesta 200**
```json
{
  "cursor": "18",
  "ordenes": [
    {"id": "h-2", "aplicar_en": "2026-12-04T05:00:00-04:00", "por": "gerente1",
     "items": [{"producto": 3, "nombre": "Gasolina premium", "precio": 260.0}]}
  ],
  "cancelar": ["h-1"],
  "ack": [{"orden_id": "h-1", "estado": "APLICADA"}],
  "ack_turnos": ["9f2c1a"],
  "intervalo_seg": 30,
  "hora_host": "2026-12-03T14:00:05Z"
}
```
- `ordenes`: nuevas desde `cursor`. `aplicar_en` ausente = inmediata. Fecha con zona explícita. `id` único y estable (idempotencia): repetirlo no duplica.
- `cancelar`: ids que el host quiere cancelar. Solo surte efecto si la orden aún está `RECIBIDA` o `PROGRAMADA`; si ya iba al Fusion, el POS la deja seguir y reporta el estado real.
- `ack_turnos`: ids de turnos cerrados que el host ya guardó. El POS deja de reenviarlos. Confirmar un id desconocido o repetido es inofensivo.
- `ack`: pares (orden, estado) que el host ya registró. El POS deja de reenviarlos. Si el estado cambia después, se reenvía el nuevo.
- `hora_host`: el POS avisa en su log si su reloj difiere más de 1 minuto.

## Garantías
- **Al menos una vez** en ambos sentidos; todo es idempotente (órdenes por `id`, resultados por `(orden_id, estado)`).
- El POS **no depende del host a la hora del cambio**: una orden `PROGRAMADA` se ejecuta aunque el enlace esté caído.
- Cancelar/modificar solo llega en la siguiente sincronización: el host debe cancelar con margen antes de la hora.

## Reparto de responsabilidades: turno vs. día
- **POS**: abre, alinea y cuadra el turno (efectivo contra ventas, totalizador de cada cara, huérfanas resueltas) y lo **sincroniza** al host. El POS no cierra días.
- **BOS (host maestro)**: ejecuta el **cierre de día**. Cuando todos los turnos del día de la estación están en el BOS y confirmados (`ack_turnos`), y no hay `turnos_abiertos` de esa estación, el BOS puede cerrar el día. La fecha operativa de un turno la decide el BOS con `abierto`/`cerrado` (zona de la estación: America/Santo_Domingo, UTC−4 sin horario de verano). Si una estación tiene un turno abierto o un cierre pendiente de llegar, el día de esa estación no se cierra.
- El simulador (`bin/sim-host`) solo guarda los turnos y los confirma; el cierre de día no está simulado.

## Usuarios, roles, terminales y claves (DISEÑO confirmado, implementación por etapas)
El BOS administra usuarios, roles y PIN; el POS los aplica (`docs/USUARIOS_BOS.md`, `contratos/permisos.md`). Campos nuevos en `/v1/sync`:

**Solicitud**: `"catalogo_permisos": 1`, `"cursor_perfiles": "7"`, `"cursor_usuarios": "42"`, `"cursor_terminales": "3"`, y los cambios de PIN hechos en el POS, hasta el `ack_pin`:
```json
"cambios_pin": [{"usuario_id": "u-17", "pin_idx": "<hex>", "base_version": 3}]
```
**Respuesta**: perfiles y usuarios nuevos o cambiados desde sus cursores, y la confirmación de los PIN:
```json
"perfiles": [
  {"nombre": "Operario", "permisos": ["venta.crear", "venta.cobrar", "venta.ver_propias"], "version": 3}
],
"cursor_perfiles": "8",
"usuarios": [
  {"id": "u-17", "nombre": "Pedro Pérez", "perfil": "Operario", "activo": true,
   "pin": {"idx": "<hex>", "version": 4, "temporal": true}}
],
"cursor_usuarios": "43",
"terminales": [
  {"id": "t-3", "nombre": "Pista 1", "tipo": "pista", "activa": true, "clave_hash": "<sha256 hex de 64>", "version": 2}
],
"cursor_terminales": "4",
"ack_pin": [{"usuario_id": "u-17", "version": 4, "aceptado": true}]
```
- Solo se envían los usuarios que pueden entrar a esa estación; los **permisos son del perfil** (nombres únicos en toda la cadena); el usuario solo trae el nombre de su perfil. El POS guarda un perfil solo si su `version` es mayor que la que tiene (idempotente).
- `pin.idx` = `HMAC-SHA256(secreto_de_la_cadena, PIN)` en hexadecimal; el PIN nunca viaja. `version` sube con cada reset o cambio.
- `activo: false` cierra las sesiones del usuario en el POS; un `pin.idx` distinto también las cierra.
- Los nombres de perfil se comparan sin distinguir mayúsculas (el POS los guarda en mayúsculas). El POS pide el directorio solo si manda `catalogo_permisos`; el host debe contestar siempre `cursor_perfiles` y `cursor_usuarios`.
- El POS aplica primero los perfiles y luego los usuarios, y avanza los cursores solo tras aplicarlos. Lo que no pudo aplicar por datos (nombre/PIN repetido, usuario nuevo sin PIN) vuelve al host en `"directorio_rechazos": [{"id","motivo"}]`.
- **PIN común**: el POS arranca en modo BOS con `-host-secreto-pin-archivo` (obligatorio con `-host-url`, mínimo 16 bytes, solo en memoria) y calcula `HMAC-SHA256(secreto, PIN)` con él; el BOS calcula `pin.idx` igual.
- **Cambio de PIN en el POS**: sube en `cambios_pin` con `base_version` (la versión del PIN sobre la que se hizo; si el usuario lo cambia otra vez antes del ack se conserva la base original y sube el último PIN) y se reenvía hasta el ack. El BOS contesta en `ack_pin` con `pin_idx` (el recibido): `aceptado: true` y la nueva `version` si `base_version` era la vigente; si no, `aceptado: false` (el BOS gana) y el PIN vigente llega por `usuarios[]`. El POS solo cierra el cambio si `pin_idx` del ack coincide con el PIN guardado. Un PIN del BOS con `pin.version` mayor reemplaza al local y cierra sesiones; con versión igual o menor, no toca el PIN.
- **Terminales (registro por código, `docs/REGISTRO_TERMINALES.md`)**: el BOS da de alta la terminal con `ip` y `dispositivo` y **sin clave**; queda pendiente hasta que se registra en el POS con un código de 6 dígitos. Sin `clave_hash`, `ip` (válida) y `dispositivo` (único) son obligatorios; con otro `dispositivo` la terminal vuelve a pendiente; solo cambia la `ip` = sigue registrada. El POS genera la clave y sube `"terminales_registradas": [{"id","clave_hash","dispositivo","ip","registrada_en"}]` hasta que el host conteste `"ack_terminales": [{"id","clave_hash"}]`. Una terminal con `ip` solo se acepta desde esa IP. Compatibilidad: el BOS puede mandar `clave_hash` (sha256 en hexadecimal) como antes. Se aplican por `id` + `version`; clave rotada o `activa: false` cierran las sesiones de esa terminal. Fallos y bloqueo por intentos son locales y una actualización no los borra. Al primer `cursor_terminales` recibido se **desactivan las terminales locales** previas (el host debe contestar siempre `cursor_terminales`). `tipo` ∈ pista|caja|panel; las inválidas o con clave repetida vuelven en `directorio_rechazos`.
- **Auditoría de accesos**: en modo BOS el POS sube su bitácora de accesos (login, fallos, bloqueos, altas, cambios de PIN; nunca PIN ni claves) en `"auditoria": [{"id","ts","terminal_id","usuario_id","actor_id","accion","detalle"}]`, hasta 200 por ciclo, siempre los de `id` mayor al último `ack_auditoria` recibido. El `id` es el de la base del POS: `(estacion, id)` identifica el evento y repetirlo es inofensivo. El host contesta `"ack_auditoria": <último id guardado>`; el POS ignora un ack mayor al último que envió.
- Simulador: `POST /admin/perfiles` y `POST /admin/usuarios` y `POST /admin/terminales` publican elementos; se entregan por cursor.
- `ack_pin.aceptado: false` (la versión base ya no es vigente, o el PIN lo usa otro usuario): el POS descarta su cambio o pide uno nuevo.
- Todo es idempotente por `id` + `version`.

**Terminales** (las registra el BOS; la clave se genera en el BOS y se muestra una sola vez): en la respuesta, junto a los usuarios:
```json
"terminales": [{"id": "t-2", "nombre": "Pista 1", "tipo": "pista", "activa": true, "ip": "192.168.1.50", "dispositivo": "serial:ABC123", "version": 1}],
"cursor_terminales": "5"
```
y en la solicitud `"cursor_terminales": "5"`. Solo viaja el hash de la clave. Desactivar una terminal cierra sus sesiones. El bloqueo por intentos fallidos es local de cada POS.

## Pendiente
Registro de la estación y rotación de claves en el host, mTLS, directorio de usuarios (nombre del operador), y ventas cerradas.
