# Referencia IFSF FDC (Part 3-27, FDC POS Standard Interface v01.01, dic 2011)

El PDF tiene derechos de IFSF (solo uso propio): **no se sube al repositorio**. Aquí solo van notas con la página del PDF.
Los XSD siguen el nombre `FDC_<Mensaje>_Request.xsd` / `_Response.xsd` / `_Unsolicited.xsd`; el Fusion de Wayne los aplica de forma estricta.

| Mensaje | Pág. | Forma (cuerpo de `POSdata`, además de `POSTimeStamp`) |
|---|---|---|
| ChangeFuelPrice | 43–44 | `<Product ProductNo="1000"><FuelMode ModeNo="1"><PriceNew>1.039</PriceNew><EffectiveDateTime>…</EffectiveDateTime></FuelMode></Product>`. **En el Fusion real: omitir `EffectiveDateTime`** (vacío da ValidationError); responde en ~7 s. Sin fecha (etiqueta vacía) o fecha pasada = inmediato. El FDC actualiza todos los surtidores y postes; si uno está desconectado lo actualiza después. Respuesta: `ErrorCode`. Después manda el no solicitado `FuelPriceChange` (pág. 80: `NewPrice`, `OldPrice`, `EffectiveDateTime`). |
| LockFuelSaleTrx / UnlockFuelSaleTrx / ClearFuelSaleTrx | 48–52 | `<DeviceClass Type="FP" DeviceID="23" TransactionSeqNo="120301"/>` |
| GetAvailableFuelSaleTrxs | 52–53 | `<DeviceClass Type="FP" DeviceID="23"/>` (`*` = todos); sin ventas: `ERRCD_NOTRANS` |
| GetFuelSaleTrxDetails | 53–54 | `<DeviceClass Type="FP" DeviceID="23" TransactionSeqNo="*"/>`; respuesta con `State`, `ReleaseToken`, `Amount`, `Volume`, `UnitPrice`, `ProductNo1`, … |
| AuthoriseFuelPoint | 59–60 | `<DeviceClass Type="FP" DeviceID="1"><MaxTrxAmount/><MaxTrxVolume/><FuelMode ModeNo="1"/><ReleasedProducts><Product ProductNo=…/></ReleasedProducts><ReleaseToken/><LockFuelSaleTrx>true</LockFuelSaleTrx></DeviceClass>`; sin productos = todos |
| ReserveFuelPoint / FreeFuelPoint | 67–68 | Asignan la cara a un POS (con heartbeats); **no** anulan una autorización. |
| TerminateFuelling | 57–58 | Detiene un despacho en curso; sin despacho "no se hace nada". **No** cancela una autorización sin usar. |
| FuelSaleTrx (no solicitado) | 77–78 | `State` Payable/Locked/Cleared, `ReleaseToken`, `Amount`, `Volume`, … |
| FPStateChange (no solicitado) | 78–79 | `DeviceState` (FDC_READY, …) y por manguera `LogicalNozzle`, `LogicalState` |

## Lo que cambia para el proyecto
- **`ChangeFuelPrice` verificado en el Fusion real** (sonda v8): sin `EffectiveDateTime`, tarda ~7 s, luego llega `FuelPriceChange`. Lo usa `fdc.CambiarPrecios` (espera 20 s).
- El estándar permite programar el cambio en el propio Fusion (`EffectiveDateTime`). **Se mantiene la decisión de que el POS guarde el calendario** (no depende de que el Fusion conserve cambios pendientes si se reinicia: pregunta 23, ni de su reloj, que en el laboratorio iba 20 min atrás).
- **No existe en el estándar un mensaje para cancelar una autorización sin usar** (pregunta 19 a Wayne sigue abierta; `Conector.Cancelar` sigue sin implementar).
- `AuthoriseFuelPoint`, `LockFuelSaleTrx`, `ClearFuelSaleTrx` y `GetFuelSaleTrxDetails` del cliente `fdc` coinciden con los ejemplos del estándar (el Fusion real aún no se probó con una venta).

## Pendiente de leer
Códigos de error (págs. 27–29), estados lógicos (30), heartbeat y reconexión (13–17), `GetFPState`/`GetTotals`/`OpenDevice` (69–74), casos de uso (84).
