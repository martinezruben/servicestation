# Contrato v0 – Estados de venta
CREADA → AUTORIZANDO → AUTORIZADA → ABIERTA → DESPACHANDO → COLGADA → COBRANDO → IMPRIMIENDO → CERRADA
Laterales: CANCELANDO, COBRO_EN_TERMINAL, COBRO_INCIERTO, COBRO_RECHAZADO, EN_HOLD, EXPIRADA, CANCELADA, DELEGADA_FLOTA, FLOTA_PENDIENTE_CONFIRMAR

Regla: todo comando lleva `request_id` (idempotente). `ReleaseToken` del FCC = id de venta del POS.

## Cancelación (implementado)
AUTORIZADA → CANCELANDO → CANCELADA. CANCELANDO **retiene la cara** (igual que AUTORIZADA) porque el Fusion aún no tiene un
comando verificado para anular una autorización (pregunta 19): liberar la cara antes dejaría al cliente despachar con una
autorización sin dueño. Sale de CANCELANDO a:
- CANCELADA: el surtidor volvió a reposo (FDC_READY) y el Fusion no tiene transacción con ese `ReleaseToken`, o el Fusion confirmó la anulación.
- ABIERTA / DESPACHANDO / COLGADA: el cliente despachó igual; la venta sigue y se cobra. No se pierde combustible entregado.
Una transacción que llega para una venta CANCELADA o FALLIDA no se cobra sola: queda en `huerfanas` para revisión.
