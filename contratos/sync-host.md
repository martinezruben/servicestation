# Contrato de sincronización POS ↔ host maestro

El **POS llama al host** (así funciona detrás del firewall de la estación). Un solo endpoint, una llamada por ciclo.
Hoy transporta **órdenes de cambio de precio** (ver `docs/SINCRONIZACION_PRECIOS.md`); más tipos (ventas, cierres) entrarán como campos nuevos.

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
  "rechazadas": [{"orden_id": "h-9", "motivo": "orden de precio no válida: precio del producto 3"}]
}
```
- `cursor`: el último que el host entregó (vacío la primera vez). El POS lo guarda solo después de guardar las órdenes recibidas.
- `resultados`: estado actual de las órdenes del host cuyo estado el host **aún no confirmó** con `ack`. Se reenvían en cada ciclo hasta el ack, así un corte no pierde resultados. Estados: `RECIBIDA`, `PROGRAMADA`, `ENVIANDO`, `APLICADA`, `FALLIDA`, `CANCELADA`.
- `precios`: precios de lista vigentes en el POS (los confirmados por el Fusion).
- `rechazadas`: órdenes que el POS no pudo aceptar por inválidas. Se reenvían en cada ciclo mientras el POS siga encendido; el host las deduplica por `orden_id`.
- `fcc_conectado` / `ultimo_error`: salud para que el host la muestre.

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
  "intervalo_seg": 30,
  "hora_host": "2026-12-03T14:00:05Z"
}
```
- `ordenes`: nuevas desde `cursor`. `aplicar_en` ausente = inmediata. Fecha con zona explícita. `id` único y estable (idempotencia): repetirlo no duplica.
- `cancelar`: ids que el host quiere cancelar. Solo surte efecto si la orden aún está `RECIBIDA` o `PROGRAMADA`; si ya iba al Fusion, el POS la deja seguir y reporta el estado real.
- `ack`: pares (orden, estado) que el host ya registró. El POS deja de reenviarlos. Si el estado cambia después, se reenvía el nuevo.
- `hora_host`: el POS avisa en su log si su reloj difiere más de 1 minuto.

## Garantías
- **Al menos una vez** en ambos sentidos; todo es idempotente (órdenes por `id`, resultados por `(orden_id, estado)`).
- El POS **no depende del host a la hora del cambio**: una orden `PROGRAMADA` se ejecuta aunque el enlace esté caído.
- Cancelar/modificar solo llega en la siguiente sincronización: el host debe cancelar con margen antes de la hora.

## Pendiente
Registro de la estación y rotación de claves en el host, mTLS, y más tipos de datos (ventas cerradas, cierres de turno).
