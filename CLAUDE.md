# Gestor de estación de servicio (República Dominicana)

Dueño: Ruben (Santo Domingo). Idioma de trabajo: **español**. Respuestas cortas y directas.

## Qué se construye
- **POS de estación** (`pos/`, Go): único dueño del Fusion FCC (Wayne, IFSF FDC), TG Veeder-Root, pagos, e-CF DGII, impresión, sync con host maestro.
- **App de terminal de pista** (Android, Sunmi V2/H10, impresora 58 mm): extensión del POS. PIN → inicio → nueva venta → surtidor abre → cuelga → cobra → imprime.
- **Panel de estación** (web, hasta 20 caras; `pos/cmd/pos/panel/`, HTML+CSS+JS sin build, embebido en el binario del POS y servido en `/panel/`; ver sección Panel) y **host maestro** (Go + PostgreSQL).
- Pagos: efectivo, tarjeta (terminales AZUL/CardNET arrancados por el POS), crédito, flota (delegación vía FCC con transacción marcada).
- Stack: Go, SQLite WAL `synchronous=FULL` (modernc, un solo escritor), PostgreSQL (host), Kotlin/Compose, TypeScript, OpenAPI.

## Dónde está cada cosa
- `docs/IFSF_FDC_REFERENCIA.md` (notas del estándar IFSF FDC con páginas; el PDF no se sube), `docs/ARQUITECTURA_POS.md` (secciones 1–21), `ARQUITECTURA_APP_TERMINAL.md`, `PLAN_CONSTRUCCION.md` (fases), `PREGUNTAS_WAYNE.md` (1–25), `PERFILES_Y_ACCESO.md`, `USUARIOS_BOS.md` (usuarios/roles/PIN los manda el BOS; diseño por confirmar).
- `contratos/openapi.yaml`, `contratos/estados-venta.md`.
- `simuladores/fcc`: simulador del Fusion (FDC, puerto 4710). `simuladores/host`: host maestro simulado (sync de precios, `contratos/sync-host.md`). `herramientas/sonda`: sonda de laboratorio (solo lectura).
- `pos/internal/`: `fdc` (cliente), `venta` (estados), `almacen` (SQLite), `servicio` (lógica y reconciliación), `acceso` (usuarios, perfiles, terminales, sesiones), `fcc` (interfaz neutral `Conector`), `router` (Message Router, solo transporte).

## Comandos
- Pruebas: `make test` (usa `-race`). Extremo a extremo del modo BOS (binario real del POS contra `sim-host`, sin Fusion): `make e2e-bos`. Compilar: `make build` (deja binarios en `bin/`).
- POS + host simulado: `bin/sim-host -clave k1`; `bin/pos ... -host-url http://127.0.0.1:9000 -host-clave-archivo clave -host-secreto-pin-archivo secreto -estacion EST01` (el secreto de PIN de la cadena, ≥16 bytes, es obligatorio con `-host-url`).
- POS contra simulador: `bin/sim-fcc -escuchar 127.0.0.1:4710` y `bin/pos -fcc 127.0.0.1:4710 -db prueba.db`.
- Instalar: `bin/pos admin primer-gerente -nombre X` y `bin/pos admin nueva-terminal -nombre N -tipo pista|caja|panel`.

## Panel (`/panel/`)
- Se abre en `http://<pos>:8080/panel/` (la raíz redirige). Es una terminal tipo `panel`: la primera vez pide la **clave de la terminal** (`pos admin nueva-terminal -tipo panel`; queda en `localStorage`) y luego el PIN (el token vive en `sessionStorage`). PIN temporal → pantalla de cambio.
- Secciones según permisos: Tablero (caras en vivo por sondeo cada 2 s, ventas en curso, chips Fusion/Modo BOS), Ventas (filtros), Turnos (mi turno, reporte 58 mm, turnos recientes, huérfanas con resolución), Precios (cambio → orden al Fusion), Accesos (usuarios y terminales de solo lectura; desbloqueo local).
- Tablero: clic en una cara abre el contexto (venta actual con lecturas y últimas ventas, solo lectura); "Por cobrar" sale de las ventas COLGADA/COBRANDO.
- Diseño: sigue el canvas de diseño de Ruben (tema oscuro con vidrio, barra superior, riel lateral, caras con colores por estado). Del diseño solo están con datos reales Tablero (caras), Ventas, Turnos, Precios y Accesos; tanques, lecturas, sync, reportes, config, "Paro total" y preautorizar/cobrar desde el panel faltan (la API aún no los da).
- Sin dependencias ni paso de compilación; todo texto de la API entra con `textContent`; CSP estricta (`default-src 'self'`, sin inline). `/v1/eventos` (WebSocket) no se usa aún: el navegador no puede mandar `X-Terminal-Key`.
- Probado con Playwright (escritorio y móvil) contra `bin/pos` + `bin/sim-fcc`; sin pruebas automáticas de UI en el repo (solo que se sirve con sus cabeceras).

## Flujo
`main` protegida; todo por PR con CI verde (ver CONTRIBUTING.md). Nunca subir PIN, claves `tk_`, `.db` ni logs reales.

## Hechos del laboratorio (Fusion Rel-5.9.9, FDC 2.2.2, Windows 10) — verificados
- Message Router TCP 3011; IFSF FDC TCP 4710 (solo tras habilitar el módulo y reiniciar); web en 80. IP de laboratorio 192.168.1.20.
- FDC: cabecera de 6 bytes (uint32 largo + uint16 algoritmo=0) + XML. `LogOn` exige `<InterfaceVersion>1.0</InterfaceVersion>`. Sin LogOn responde NoLogon.
- Keepalive del POS: `FDCMessage MessageType="POS_Ready"` (con guion bajo) cada 10 s con MessageID creciente; `POSReady` se rechaza y el Fusion cierra. El Fusion manda `FDC_Ready` cada 10 s.
- XSD estricto. `GetTotals` necesita `DeviceClass Type="FP" DeviceID="*" NozzleNo="*"`. `GetTLGConfiguration` da WrongConfiguration sin tanques.
- Router: `len|5|2||POST|EVENT|dest|orig|params|^`, largo = len(cuerpo) − 2. Respuestas `RES_*` (dest = IP:puerto del POS), eventos `EVT_*` con usuario GUEST, parámetros `K=V` terminados en `__PP=1`. Verificado: `REQ_FCRT_PUMPS_CONFIG` (`PC=x|MID=1`), `REQ_FCRT_GRADES_CONFIG` (precio `G00iL01`), `REQ_PUMP_GET_TOTALS_ID_00p` (`H{h}TV/TM`), `REQ_PUMP_GET_INFO_ID_00p`, `REQ_PUMP_STATUS_ID_000` (contesta con un `EVT_PUMP_STATUS_CHANGE` por surtidor, `ST=ERROR` en el lazo vacío).
- Config del laboratorio: 4 surtidores × 3 mangueras (productos 3, 6, 8), sin tanques, modo Full Service (hay que pasar a autoservicio), USD/galones (RD usa pesos), precios 999.9, surtidores en FDC_ERRORSTATE porque nada responde en el lazo.
- **Sin verificar contra el Fusion real**: formatos de AuthoriseFuelPoint, Lock, Clear y GetFuelSaleTrxDetails (el simulador sigue el estándar IFSF; Wayne ya se desvió en POS_Ready). Probar apenas haya un surtidor o simulador en el lazo.
- **Verificado con sonda (3 dic 2026):** `GetFuelPrices` NO existe (FormatError); el precio se lee con `GetDSPConfiguration`: un `DeviceClass Type="DSP"` por surtidor con `Product ProductNo` y `<FuelPrice ModeNo="1">` (hoy 999.9). `GetFuelSaleTrxDetails` con `DeviceID="1"` + `TransactionSeqNo` responde Success vacío sin ventas. Productos del Fusion: 3, 6, 7, 8, 9 (el lazo usa 3, 6, 8). **El reloj del Fusion iba ~20 min atrás del de lnxsrv001**: ojo con cambios de precio programados por hora. **`ChangeFuelPrice` VERIFICADO (sonda v8, 3 dic 2026)**: forma IFSF `<Product ProductNo="3"><FuelMode ModeNo="1"><PriceNew>1.5</PriceNew></FuelMode></Product>` SIN `EffectiveDateTime` → Success, cambia el precio en los 4 DSP, **tarda de 1 a 7 s en responder** (timeout 20 s) y luego manda el no solicitado `FuelPriceChange` (NewPrice/OldPrice/EffectiveDateTime). Con `<EffectiveDateTime></EffectiveDateTime>` vacío → ValidationError. El precio del producto 3 se restauró a 999.9 (sonda v9, 3 dic 2026; esa vez el Fusion respondió en ~1 s: la latencia varía de 1 a 7 s). Falta probar una fecha futura en `EffectiveDateTime` (no se usará: el POS guarda el calendario).
- Mi entorno en la nube no alcanza IPs privadas: las pruebas contra el Fusion las corre Ruben en su Linux (lnxsrv001) y manda los logs.

## Decisiones de diseño
- Estados de venta: CREADA, AUTORIZANDO, AUTORIZADA, ABIERTA, DESPACHANDO, COLGADA, COBRANDO, CERRADA, CANCELADA, FALLIDA. Reserva atómica de cara con índice único parcial; idempotencia por `request_id`; `ReleaseToken` = id de venta del POS.
- Lectura inicial guardada por venta; anomalías con tolerancia 0.01. Sin Fusion conectado no se crean ventas. Reconciliación al conectar y cada minuto (ver README).
- Acceso (modo autónomo; con BOS los usuarios, roles y PIN los define el BOS): PIN 4–6 dígitos único entre activos (HMAC), clave de terminal en `X-Terminal-Key`, una sesión por terminal, bloqueo por terminal tras 5 fallos, PIN temporal obligatorio de cambiar. Perfiles: Gerente, Asistente, Operario. Operador y terminal salen de la sesión. **RBAC**: el permiso es del PERFIL (tabla `perfiles`), el usuario solo tiene un perfil; con `-host-url` el POS está en modo BOS (usuarios/perfiles/PIN bajan de `/v1/sync`, la administración local da 403 `GESTIONADO_POR_BOS`, etapas 1–5 y 7 hechas (terminales con `clave_hash` desde el BOS; la bitácora de accesos sube al BOS con ack): PIN con secreto de la cadena y cambios de PIN hacia el BOS con versión, el BOS gana conflictos; probado de extremo a extremo con `make e2e-bos`).

## Pendiente
1. (Resuelto: carreras en el simulador corregidas.) Ruben corre en el laboratorio `bin/sonda -host 192.168.1.20 -modo fdc` (solo lectura: GetFuelPrices, GetFuelSaleTrxDetails) y, opcional, `-escribir-precio 3=1.5 -restaurar 3=999.9` (sonda v9: espera respuestas por RequestID, prueba la forma IFSF de ChangeFuelPrice y siempre restaura; exige `-restaurar`; para dejar el precio en 999.9: `-escribir-precio 3=999.9 -restaurar 3=999.9`) y manda `sonda.log`.
2. Cierre de turno por operador: **hecho**: el operador abre turno indicando sus surtidores (`POST /v1/turnos {caras}`, obligatorio para vender; una cara no puede estar en dos turnos abiertos; `PUT /v1/turnos/actual/caras` para cambiarlas); `POST /v1/turnos/actual/cierre` cuadra el efectivo contado contra las ventas CERRADA en efectivo, informa totales por forma de pago y por cara, y bloquea si hay ventas sin terminar. **Cuadre por totalizador hecho** (lee `Totales()` al abrir, al cambiar caras y al cerrar; `totalizadores[]` por cara con OK/DIFERENCIA/SIN_LECTURA; una cara soltada no se retoma en el mismo turno). **Asignación por supervisor hecha** (`POST /v1/turnos {operador}` y `PUT /v1/turnos/{id}/caras`, permiso `turnos.asignar`). **Huérfanas hecho** (`GET /v1/huerfanas`, `POST /v1/huerfanas/{id}/resolucion` con motivo+nota; bloquean el cierre del turno que tenga esa cara; resolver NO limpia la transacción en el Fusion). **El cierre de día es del BOS, no del POS**: el POS cuadra el turno y lo sincroniza (`turnos_cerrados` / `turnos_abiertos` / `ack_turnos` en `/v1/sync`, ver `contratos/sync-host.md`); el BOS cierra el día cuando todo llegó. Falta: cierre de lote del terminal de tarjetas, usuarios/roles/PIN desde el BOS (`docs/USUARIOS_BOS.md`, por confirmar; reemplaza el "directorio de usuarios" hacia el BOS), cierre de día en el BOS real. **Reporte de turno hecho** (`GET /v1/turnos/{id|actual}/reporte`, texto a 32 columnas; imprimirlo es de la app).
3. Cancelar autorizaciones sin usar: `DELETE /v1/ventas/{id}` y estado CANCELANDO ya existen y retienen la cara; falta el comando que anula la autorización en el Fusion (`Conector.Cancelar`, pregunta 19 a Wayne).
4. Probar surtidores reales/simulados en el lazo; ajustar formatos.
5. Configurar el Fusion de laboratorio: autoservicio, pesos, precios, tanques.
6. Sincronización de precios host → POS → Fusion, inmediata o programada (`docs/SINCRONIZACION_PRECIOS.md`). Lado del POS hecho contra el simulador (órdenes, planificador, verificación); cliente de sync POS→host hecho contra `bin/sim-host` (flags `-host-url -host-clave-archivo -estacion`); falta verificar `ChangeFuelPrice`/`GetFuelPrices` contra el Fusion real, el host real, claves por estación y mTLS.
7. Tarjetas AZUL/CardNET, flota, e-CF DGII, reportes, TG, host, panel, app Android.
8. Adaptador del Message Router (`pos/internal/router`): marco, conexión, suscripción, ECHO y **lecturas verificadas** con el log real (Precios por `REQ_FCRT_GRADES_CONFIG`, Totales por `REQ_PUMP_GET_TOTALS_ID_00p`, Estados/eventos por `EVT_PUMP_STATUS_CHANGE_ID_00p`). Faltan autorizar/limpiar/detalle de venta/cambiar precios (nombres sin verificar; REQ_PUMP_AUTH, REQ_PRICES_SET_NEW_PRICE_CHANGE: pedir a Wayne o probar con la sonda), el mensaje de vida real y los valores de `ST` distintos de ERROR (hace falta un surtidor en el lazo). Nota: el Router del laboratorio reporta `BR=Gilbarco`.
