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

## Pendiente
Registro de la estación y rotación de claves en el host, mTLS, directorio de usuarios (nombre del operador), y ventas cerradas.
