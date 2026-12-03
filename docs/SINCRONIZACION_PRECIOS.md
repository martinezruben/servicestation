# Sincronización de precios: host → POS → Fusion

Requisito (Ruben, 3 dic 2026): los precios se definen en el **host maestro**, se envían al **POS** y el POS los envía al **Fusion**.
El cambio puede ser **inmediato** o **programado para una hora de un día determinado**.

## Flujo
1. El host crea una **orden de cambio de precios**: `id` (idempotente), lista de `{producto, precio}`, y `aplicar_en` (vacío = inmediato; si no, fecha y hora con zona `America/Santo_Domingo`).
2. El host la envía al POS. El POS la guarda en SQLite y responde RECIBIDA. Repetir el mismo `id` devuelve el resultado original.
3. El POS la aplica: de inmediato, o cuando llegue `aplicar_en`. **El POS guarda el calendario**, así la orden se cumple aunque se caiga el enlace con el host.
4. El POS manda el cambio al Fusion y **verifica leyendo los precios del Fusion** que el cambio quedó aplicado. Solo entonces actualiza el precio de lista del POS y publica `precios.actualizados`.
5. El POS informa el resultado al host (cola de salida): APLICADA o FALLIDA con el motivo.

## Estados de la orden
`RECIBIDA → PROGRAMADA → ENVIANDO → APLICADA`  ·  `FALLIDA`  ·  `CANCELADA` (el host puede cancelar una programada antes de su hora).
- Inmediata: pasa directo de RECIBIDA a ENVIANDO.
- Si el Fusion no responde: reintentos con espera creciente; pasado un tiempo máximo (por definir) queda FALLIDA y el host recibe alerta. Nunca se da por aplicada sin verificar.
- Si el POS estaba apagado a la hora programada: al arrancar aplica las vencidas, en orden, y marca el atraso.
- Dos órdenes sobre el mismo producto se aplican en orden de `aplicar_en`; una nueva inmediata no borra las programadas.

## Decisiones propuestas
| Tema | Propuesta | Por qué |
|---|---|---|
| Quién guarda la hora | **El POS** y lo envía al Fusion cuando llega la hora | Funciona con cualquier protocolo (FDC no tiene programación verificada) y no depende del host. Alternativa: programación nativa del Fusion por Router (`REQ_PRICES_SET_NEW_PRICE_CHANGE` con fecha y hora): se evaluará cuando Wayne responda la pregunta 11. |
| Precio de lista del POS | Cambia **solo cuando el Fusion confirma**, no al recibir la orden | Evita que la app muestre un precio que el surtidor no cobra. |
| Ventas en curso | Conservan el precio con que arrancaron; el cambio no se aplica a una cara con venta activa hasta que quede libre, o se acepta el comportamiento del Fusion (por confirmar con Wayne) | Una venta nunca debe cambiar de precio a medias. |
| Zona horaria | Todo en UTC por dentro; `aplicar_en` con zona explícita; la hora del POS se compara con el Fusion y se alerta si difieren | Evita cambios a hora equivocada. |
| Cambio manual en la estación | `PUT /v1/precios/{producto}` (ya existe, permiso `precios.cambiar`) pasa a crear una orden inmediata de origen `local`, para estaciones sin host | Una sola ruta hacia el Fusion; todo cambio queda auditado. |
| Auditoría | Cada orden guarda quién la creó (host o usuario), cuándo se recibió, envió y aplicó, y la lectura de precios antes y después | Los precios son dinero. |

## Qué falta para construirlo
- **Formato de cambio de precio en el Fusion (sin verificar).** FDC: `ChangeFuelPrice` / `GetModeTable`; Router: `REQ_PRICES_SET_NEW_PRICE_CHANGE`. El simulador seguiría el estándar IFSF y Wayne ya se desvió en otros mensajes: hay que probarlo en el laboratorio (Ruben) o con la respuesta de Wayne (pregunta 11 y nuevas abajo).
- `Conector.CambiarPrecio` y `Conector.Precios` (lectura para verificar), hoy inexistentes; arrancan como `ErrNoImplementado`.
- Tabla `ordenes_precio` y planificador en el POS; endpoints para el host (`POST /v1/precios/ordenes`, `GET`, `DELETE` para cancelar).
- **Host maestro** (no existe aún): las pantallas y la cola de órdenes. El contrato POS ↔ host se define en `contratos/` antes de construirlo.

## Preguntas nuevas para Wayne
23. ¿Un cambio de precio programado por FDC/Router se conserva si el Fusion se reinicia antes de la hora? ¿Cuántos cambios pendientes admite?
24. ¿Qué pasa con una venta en curso en un surtidor cuando entra el nuevo precio? ¿Hay un modo de aplicar solo con la cara en reposo?
25. ¿Cómo se lee el precio vigente por producto/manguera para confirmar que se aplicó (FDC y Router)?

## Fuera de alcance por ahora
Precios por cliente o por forma de pago, descuentos, y cambios de precio de productos que no son combustible.
