# App de terminal de pista (Android)

Extensión del POS (`docs/ARQUITECTURA_APP_TERMINAL.md`): PIN → inicio (última venta) → nueva venta → surtidor abre → cuelga → cobra → imprime.
**No habla con el Fusion, la TG ni el host**: todo pasa por la API REST del POS (`contratos/openapi.yaml`). La app pide, el POS decide.

## Estado (v0.1)
Hecho y probado con pruebas JVM (27):
- `data/PosApi`: cliente REST (OkHttp). `X-Terminal-Key` + token de sesión; `request_id` estable: si la respuesta de `POST /v1/ventas` no llega se reintenta con el **mismo** id (el POS devuelve la venta original).
- `domain/Controlador`: máquina de pantallas con un solo `Estado` inmutable. PIN, cambio de PIN temporal, inicio con la última venta, nueva venta (cara disponible, combustible de la lista de precios, pago, monto 0–100 000), seguimiento por sondeo cada 1,5 s, cobrar (`venta.cobrar`), cancelar (solo CREADA/AUTORIZADA), "Reconectando…" sin afectar el despacho, retomar la venta en curso al reabrir, cara ocupada → vuelve a elegir cara.
- `printing`: interfaz `ReceiptPrinter`, comprobante de 32 columnas (`Recibo58`), codificador ESC/POS (CP858), respaldo `EscPosPrinter` sobre cualquier flujo. Si falla la impresión la venta **no se revierte** y se puede reintentar.
- `ui`: Compose (tema oscuro, botones ≥ 56 dp, color + icono), pantalla de configuración inicial (URL del POS y clave `pos admin nueva-terminal -tipo pista`, guardadas con EncryptedSharedPreferences), `FLAG_SECURE` (sin capturas con el PIN).

## Pendiente (no se pudo hacer sin equipo o sin API del POS)
- **Adaptadores `SunmiPrinter` / `H10Printer`**: necesitan el equipo real y su SDK; `Impresoras.paraDispositivo` devuelve `SinImpresora` y la app avisa sin cerrar la venta. Confirmar el modelo (¿"V10"?, docs §3.1).
- **Comprobante fiscal (e-CF, QR, código de seguridad)**: el POS aún no lo emite; hoy se imprime un comprobante interno. Reimpresión, correo y QR: `POST /v1/ventas/{id}/reimpresion` todavía responde 404.
- **WebSocket**: hoy se sondea `GET /v1/ventas/{id}`. El POS ya tiene `/v1/eventos` (cabeceras `X-Terminal-Key` + `Authorization`); falta `venta.avance`.
- Pago con tarjeta/flota en la app (el POS aún no cobra con terminal bancario); modo quiosco (lock task); TLS con certificado fijado (hoy `usesCleartextTraffic` para el laboratorio); nivel de batería hacia el POS.
- No se probó en un dispositivo ni en emulador (el entorno de nube no los tiene): solo compilación, APK de depuración y pruebas JVM.

## Compilar
```bash
cd app-terminal && ./gradlew testDebugUnitTest assembleDebug   # APK en app/build/outputs/apk/debug/
```
Requiere JDK 17 y Android SDK 35 (`local.properties` con `sdk.dir=...` o `ANDROID_HOME`). Probar contra el simulador:
`bin/sim-fcc -escuchar 127.0.0.1:4710`, `bin/pos -fcc 127.0.0.1:4710 -db prueba.db`, y en la app `http://<IP del POS>:8080`.
