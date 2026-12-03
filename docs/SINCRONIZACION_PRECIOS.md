# Sincronización de precios: host → POS → Fusion

Requisito (Ruben, 3 dic 2026): los precios se definen en el **host maestro**, se envían al **POS** y el POS los envía al **Fusion**.
El cambio puede ser **inmediato** o **programado para una hora de un día determinado**.

**Confirmado:** en el host se programa el cambio (producto, precio, y día y hora o inmediato). Esa información **baja al POS en la
próxima sincronización** y **el POS decide si ya debe ejecutarlo o esperar a que llegue la hora**.

## Flujo
1. El host crea una **orden de cambio de precios**: `id` (idempotente), lista de `{producto, precio}`, y `aplicar_en` (vacío = inmediato; si no, fecha y hora con zona `America/Santo_Domingo`).
2. La orden **baja al POS en la próxima sincronización** (el POS sincroniza con el host cada cierto intervalo; es el POS quien llama, así funciona detrás del firewall de la estación). El POS la guarda en SQLite y la confirma como RECIBIDA. Repetir el mismo `id` devuelve el resultado original.
3. **El POS decide cuándo ejecutarla**: si no tiene `aplicar_en`, o la hora ya pasó, la ejecuta enseguida; si es futura, la deja PROGRAMADA y la ejecuta cuando su reloj llegue a esa hora. **El POS guarda el calendario**, así la orden se cumple aunque se caiga el enlace con el host después de recibirla.
4. El POS manda el cambio al Fusion y **verifica leyendo los precios del Fusion** que el cambio quedó aplicado. Solo entonces actualiza el precio de lista del POS y publica `precios.actualizados`.
5. El POS informa el resultado al host (cola de salida): APLICADA o FALLIDA con el motivo.

## Estados de la orden
`RECIBIDA → PROGRAMADA → ENVIANDO → APLICADA`  ·  `FALLIDA`  ·  `CANCELADA` (el host puede cancelar una programada antes de su hora).
- "Inmediato" significa **en cuanto el POS reciba la orden**, o sea en la próxima sincronización: no es instantáneo. El intervalo de sincronización (por definir, por ejemplo 30 s a 1 min) es el retraso máximo de un cambio inmediato; el host debe mostrarlo.
- Inmediata, o con la hora ya vencida al recibirla: pasa directo de RECIBIDA a ENVIANDO (si llegó tarde se marca el atraso).
- Programada: el POS **no depende del host a la hora del cambio**. Una orden ya recibida se cumple aunque el host esté caído; en cambio, **cancelar o modificar** una orden solo llega al POS en la sincronización, por eso el host debe cancelar con margen antes de la hora.
- Si el Fusion no responde: reintentos con espera creciente; pasado un tiempo máximo (por definir) queda FALLIDA y el host recibe alerta. Nunca se da por aplicada sin verificar.
- Si el POS estaba apagado a la hora programada: al arrancar aplica las vencidas, en orden, y marca el atraso.
- Dos órdenes sobre el mismo producto se aplican en orden de `aplicar_en`; una nueva inmediata no borra las programadas.

## Decisiones propuestas
| Tema | Propuesta | Por qué |
|---|---|---|
| Quién guarda la hora | **El POS** (confirmado) y lo envía al Fusion cuando llega la hora | Funciona con cualquier protocolo (FDC no tiene programación verificada) y no depende del host. Alternativa: programación nativa del Fusion por Router (`REQ_PRICES_SET_NEW_PRICE_CHANGE` con fecha y hora): se evaluará cuando Wayne responda la pregunta 11. |
| Precio de lista del POS | Cambia **solo cuando el Fusion confirma**, no al recibir la orden | Evita que la app muestre un precio que el surtidor no cobra. |
| Ventas en curso | Conservan el precio con que arrancaron; el cambio no se aplica a una cara con venta activa hasta que quede libre, o se acepta el comportamiento del Fusion (por confirmar con Wayne) | Una venta nunca debe cambiar de precio a medias. |
| Zona horaria | Todo en UTC por dentro; `aplicar_en` con zona explícita; la hora del POS se compara con el Fusion y se alerta si difieren | Evita cambios a hora equivocada. |
| Cambio manual en la estación | `PUT /v1/precios/{producto}` (ya existe, permiso `precios.cambiar`) pasa a crear una orden inmediata de origen `local`, para estaciones sin host | Una sola ruta hacia el Fusion; todo cambio queda auditado. |
| Auditoría | Cada orden guarda quién la creó (host o usuario), cuándo se recibió, envió y aplicó, y la lectura de precios antes y después | Los precios son dinero. |

## Estado de la implementación (lado del POS)
Hecho y probado contra el simulador: tabla `ordenes_precio`, planificador, aplicación con verificación, reintentos con espera
creciente, cancelación, auditoría (`antes`/`despues`), eventos `precios.orden` y `precios.actualizados`, y los endpoints
`/v1/precios/ordenes` (el cambio manual `PUT /v1/precios/{producto}` crea una orden `local` inmediata).
- El POS lee los precios del Fusion antes y después, y solo da la orden por APLICADA si coinciden. Un rechazo permanente
  (`ERRCD_BADPROD`, `ERRCD_BADVAL`) o un protocolo sin esta función la deja FALLIDA de inmediato; lo demás se reintenta
  (`MaxIntentosPrecio`, `EsperaPrecio`). Sin Fusion conectado la orden espera y no gasta intentos.
- Las órdenes se procesan en orden de hora; una orden que espera un reintento detiene a las siguientes, para que dos cambios
  del mismo producto nunca se crucen.
- Una orden que quedó ENVIANDO cuando el POS cayó se retoma al arrancar.
- **Lectura de precios verificada (3 dic 2026):** `GetFuelPrices` no existe; el POS lee con `GetDSPConfiguration` (precio por surtidor y modo; si un producto difiere entre surtidores el POS lo trata como error). **`ChangeFuelPrice` existe en el Fusion**; la sonda v7 probó 3 formas inventadas (ValidationError). El estándar IFSF §14.12 da la forma real (`Product/FuelMode/PriceNew/EffectiveDateTime`, ver `docs/IFSF_FDC_REFERENCIA.md`); **verificada en el Fusion de laboratorio**: hay que omitir `EffectiveDateTime` (vacío da ValidationError), el Fusion tarda ~7 s en responder y luego manda `FuelPriceChange`. El estándar permite que el Fusion guarde el cambio programado, pero se mantiene el calendario en el POS. El Router devuelve "no implementado". Probar en el laboratorio antes de confiar.
- **Cliente de sincronización hecho** (`pos/internal/sincronizacion`, contrato en `contratos/sync-host.md`): el POS llama al host
  cada 30 s (ajustable por el host), baja órdenes y cancelaciones, y reporta resultados hasta que el host los confirma.
  Autenticación: clave de estación en `Authorization: Bearer`, HTTPS obligatorio salvo localhost. Probado con un host simulado
  (`bin/sim-host`).
- Pendiente: el host real, registro/rotación de claves y mTLS, y la política con ventas en curso (hoy solo se avisa en el log; pregunta 24).

## Qué falta para construirlo
- **Formato de cambio de precio en el Fusion (sin verificar).** FDC: `ChangeFuelPrice` / `GetModeTable`; Router: `REQ_PRICES_SET_NEW_PRICE_CHANGE`. El simulador seguiría el estándar IFSF y Wayne ya se desvió en otros mensajes: hay que probarlo en el laboratorio (Ruben) o con la respuesta de Wayne (pregunta 11 y nuevas abajo).
- Verificar `ChangeFuelPrice` / `GetFuelPrices` (o los del Router) contra el Fusion.
- **Host maestro** (no existe aún): las pantallas y la cola de órdenes. El contrato POS ↔ host se define en `contratos/` antes de construirlo, incluido el intervalo de sincronización y cómo el POS pide órdenes nuevas y reporta resultados (cola de salida).

## Preguntas nuevas para Wayne
23. ¿Un cambio de precio programado por FDC/Router se conserva si el Fusion se reinicia antes de la hora? ¿Cuántos cambios pendientes admite?
24. ¿Qué pasa con una venta en curso en un surtidor cuando entra el nuevo precio? ¿Hay un modo de aplicar solo con la cara en reposo?
25. ¿Cómo se lee el precio vigente por producto/manguera para confirmar que se aplicó (FDC y Router)?

## Fuera de alcance por ahora
Precios por cliente o por forma de pago, descuentos, y cambios de precio de productos que no son combustible.
