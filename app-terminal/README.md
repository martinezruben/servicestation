# App de terminal de pista (Android)

Extensión del POS (`docs/ARQUITECTURA_APP_TERMINAL.md`): PIN → inicio (última venta) → nueva venta → surtidor abre → cuelga → cobra → imprime.
**No habla con el Fusion, la TG ni el host**: todo pasa por la API REST del POS (`contratos/openapi.yaml`). La app pide, el POS decide.

## Estado (v0.1)
Interfaz según el canvas de diseño de Ruben (`PosAndroid.dc.html`: tema oscuro con vidrio, degradado violeta→azul, cabecera, progreso de 5 pasos, barra de acción). Pantallas: PIN, inicio, precios, reimpresión, surtidor → producto → pago → monto (RD$/gal, teclado) → confirmar, seguimiento (autorizando/abierto/despachando/cobro/listo con el comprobante). Capturas reales sin dispositivo: `./gradlew testDebugUnitTest --tests '*CapturasTest*'` → `app/build/reports/paparazzi/`.

Diferencias con el diseño, por lo que el POS aún no tiene: Tarjeta y Flota deshabilitadas (fases 4 y 5); "Lleno" deshabilitado (confirmar con Wayne cómo preautorizar sin monto); toggle de RNC/E31 deshabilitado (llega con el e-CF); Correo y QR PDF muestran "pendiente" (la reimpresión local sí imprime una copia marcada); **registro de la terminal por código** (muestra su ID `serial:`/`android:` para darla de alta en el BOS; el código de 6 dígitos del POS entra solo; sin probar en equipo: ¿deja Android leer el serial?); el PIN es de 4 dígitos y entra solo al teclear el cuarto (sin tecla OK); fuente Inter incluida (OFL, `res/font/inter.ttf`); sin campos de flota/crédito (el POS no los recibe).

Hecho y probado con pruebas JVM (38):
- `data/PosApi`: cliente REST (OkHttp). `X-Terminal-Key` + token de sesión; `request_id` estable: si la respuesta de `POST /v1/ventas` no llega se reintenta con el **mismo** id (el POS devuelve la venta original).
- `domain/Controlador`: máquina de pantallas con un solo `Estado` inmutable. PIN, cambio de PIN temporal, inicio con la última venta, nueva venta (cara disponible, combustible de la lista de precios, pago, monto 0–100 000), seguimiento en vivo por WebSocket (`/v1/eventos`: un `venta.estado` de la venta propia dispara la relectura por REST; reconecta solo y relee; sondeo de respaldo cada 10 s, o cada 1,5 s si el socket está caído), cobrar (`venta.cobrar`), cancelar (solo CREADA/AUTORIZADA), "Reconectando…" sin afectar el despacho, retomar la venta en curso al reabrir, cara ocupada → vuelve a elegir cara.
- `printing`: interfaz `ReceiptPrinter`, comprobante de 32 columnas (`Recibo58`), codificador ESC/POS (CP858), respaldo `EscPosPrinter` sobre cualquier flujo. Si falla la impresión la venta **no se revierte** y se puede reintentar.
- `ui`: Compose (tema oscuro, botones ≥ 56 dp, color + icono), pantalla de configuración inicial (URL del POS y clave `pos admin nueva-terminal -tipo pista`, guardadas con EncryptedSharedPreferences), `FLAG_SECURE` (sin capturas con el PIN).

## Pendiente (no se pudo hacer sin equipo o sin API del POS)
- **`H10Printer` hecho, sin probar en un H10** (servicio de Senraise `recieptservice.com.recieptservice`, `printEpson`, sin corte; mismo patrón que coupons_android, que ya imprime ahí): se elige si el servicio está instalado. Falta probarlo en el equipo (¿abre el servicio?, ¿salen bien ñ y tildes en CP858?). **`SunmiPrinter`** sigue pendiente: `Impresoras.paraDispositivo` devuelve `SinImpresora` en otros equipos y la app avisa sin cerrar la venta. Confirmar el modelo (¿"V10"?, docs §3.1).
- **Comprobante fiscal (e-CF, QR, código de seguridad)**: el POS aún no lo emite; hoy se imprime un comprobante interno. Reimpresión, correo y QR: `POST /v1/ventas/{id}/reimpresion` todavía responde 404.
- `venta.avance` (monto/volumen en curso): el POS aún no lo emite; mientras tanto el avance sale del sondeo.
- Pago con tarjeta/flota en la app (el POS aún no cobra con terminal bancario); TLS con certificado fijado (hoy `usesCleartextTraffic` para el laboratorio); nivel de batería hacia el POS.
- No se probó en un dispositivo ni en emulador (el entorno de nube no los tiene): solo compilación, APK de depuración y pruebas JVM.

## Quiosco
Pantalla completa inmersiva + `startLockTask()` en `onResume`. Con el equipo como Device Owner (MDM) el bloqueo es silencioso; sin él Android pide fijar la pantalla y el operario puede salir con un gesto. Falta registrar la app como lock-task en el MDM [CONFIRMAR] y el nivel de batería hacia el POS (el POS no tiene endpoint).

## Compilar
```bash
cd app-terminal && ./gradlew testDebugUnitTest assembleDebug   # APK en app/build/outputs/apk/debug/
```
Requiere JDK 17 y Android SDK 35 (`local.properties` con `sdk.dir=...` o `ANDROID_HOME`). Probar contra el simulador:
`bin/sim-fcc -escuchar 127.0.0.1:4710`, `bin/pos -fcc 127.0.0.1:4710 -db prueba.db`, y en la app `http://<IP del POS>:8080`.
