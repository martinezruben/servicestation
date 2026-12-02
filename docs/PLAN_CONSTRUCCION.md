# Plan de construcción – POS de estación, app de terminal, panel y host

## 1. Principios
- Un solo dueño del Fusion y la TG: el **POS**. La app de pista y el panel solo hablan con el POS. El host solo habla con el POS.
- **Contratos primero**: OpenAPI (terminal/panel ↔ POS), esquema de eventos (POS ↔ host) y una interfaz `FccConnector` (POS ↔ Fusion). Cada proyecto avanza contra simuladores, sin esperar al hardware.
- Cada fase termina con algo que corre y se prueba con el simulador, y con criterios de aceptación medibles.

## 2. Organización del repositorio (monorepo)
```
/contratos     OpenAPI, esquemas de eventos, ejemplos de mensajes FDC/Router
/pos           servicio central (Go, SQLite WAL)
/app-terminal  Android (Kotlin, Compose)
/panel         web (TypeScript)
/host          maestro (Go, PostgreSQL)
/simuladores   FCC (FDC + Router), TG, terminal de tarjeta, terminal de flota
/docs          arquitectura, plan, runbooks, preguntas a Wayne
```
Reglas: cambios en `/contratos` requieren revisión de los tres consumidores; versionado semántico del contrato; CI por carpeta; pruebas de contrato en cada PR.

## 3. Equipos y orden de trabajo
| Línea | Depende de | Puede avanzar en paralelo con |
|---|---|---|
| Contratos + simuladores | nada | todo |
| POS (núcleo, conector, ventas) | contratos, simulador FCC | app, panel |
| App terminal | contrato REST/WebSocket del POS (con POS simulado) | POS |
| Panel | mismo contrato | POS, app |
| Host | esquema de eventos | POS (con POS simulado) |
| Cobro tarjeta / flota / e-CF | núcleo del POS estable | app, panel |

## 4. Fases del módulo POS

### Fase 0 – Cimientos (1–2 semanas)
- Monorepo, CI, estándares, logging estructurado.
- Contratos v0: estados de venta, comandos con `request_id`, eventos del terminal.
- **Simulador FCC** v1: estados del surtidor, autorización con `ReleaseToken`, venta, bloqueo y limpieza, totalizadores, cortes de conexión.
- Esquema SQLite y migraciones.
- **Aceptación:** simulador y un cliente de prueba completan una venta; CI verde.

### Fase 1 – Conector con el Fusion (2–3 semanas)
- `FccConnector` con adaptador IFSF FDC: login, latido, configuración, estados, autorizar, bloquear, limpiar, totalizadores.
- Reconexión con espera creciente; reconciliación al arrancar (ventas pendientes, ventas no controladas).
- Segundo adaptador (Message Router) solo si Wayne lo confirma como necesario.
- **Aceptación:** 24 h de pruebas de caos contra el simulador sin perder ni duplicar ventas; contra el Fusion real en banco de pruebas, una venta completa con lectura inicial y final.

### Fase 2 – Núcleo de ventas (2–3 semanas)
- Máquina de estados completa, reserva atómica de cara, idempotencia, expiración de preautorizaciones, cancelación y hold.
- Registro de cada venta con lectura inicial y final y detección de anomalías.
- Cobro en efectivo y crédito; cierre; impresión mediante interfaz de impresora.
- Cola de salida (outbox) para sincronizar con el host.
- **Aceptación:** pruebas de concurrencia (2 terminales, misma cara), reinicio del POS en medio de una venta sin pérdida, todas las transiciones cubiertas.

### Fase 3 – Superficie para terminales y panel (2 semanas)
- API REST + WebSocket, PIN de operario, registro de dispositivo, sesiones.
- Tablero en vivo para el panel; consulta de últimas ventas; reimpresión, correo y QR.
- **Aceptación:** app y panel reales (aunque sea prototipo) operan contra el POS con simulador.

### Fase 4 – Cobro con terminal de tarjeta (2–3 semanas)
- Interfaz `CardTerminal` con adaptador por banco (AZUL / CardNET) y simulador.
- Estados `COBRO_EN_TERMINAL`, `COBRO_INCIERTO`, `COBRO_RECHAZADO`; conciliación de cobros inciertos.
- **Depende de:** documentación de cada banco. Nunca se guarda el número de tarjeta, solo referencia.
- **Aceptación:** todos los casos de la tabla de fallos (timeout, respuesta tardía, doble envío, cancelación) con el simulador.

### Fase 5 – Flota por delegación (2 semanas)
- Autorización delegada con `ReleaseToken` marcado, tiempo máximo, recuperación de transacciones huérfanas.
- **Depende de:** confirmación de Wayne sobre dos clientes y bloqueos.
- **Aceptación:** caída del POS, del terminal de flota y del Fusion durante la delegación sin dejar una venta sin dueño.

### Fase 6 – Fiscal y turnos (2–3 semanas)
- e-CF (E32 y E31), proveedor y contingencia por definir; secuencias, anulaciones.
- Turnos, cuadre por surtidor, producto y día; reportes; lectura de tanques desde TG.
- **Aceptación:** cuadre de un turno de prueba coincide con totalizadores y con el cobro por forma de pago.

### Fase 7 – Producción (2–3 semanas)
- Instalación en Mac mini (launchd, reinicio tras corte, UPS, respaldo de base de datos).
- Monitoreo, alertas, actualización remota con reversa.
- Piloto en una estación, luego despliegue gradual.
- **Aceptación:** una semana de piloto sin incidentes bloqueantes; procedimiento de recuperación probado.

## 5. App de terminal (en paralelo)
| Fase | Contenido | Aceptación |
|---|---|---|
| A0 | Proyecto, navegación, cliente del POS simulado | Flujo de venta con datos falsos |
| A1 | PIN, inicio, nueva venta, notificaciones de apertura y fin | Venta completa contra POS con simulador |
| A2 | Impresión: interfaz con adaptador Sunmi y respaldo ESC/POS | Recibo correcto en el equipo real |
| A3 | Reimpresión, correo, QR, precios | Todo el menú de inicio operativo |
| A4 | Pago en terminal y flota | Casos de fallo de las fases 4 y 5 |
| A5 | Modo kiosco, MDM, actualización | Piloto con 2–3 equipos |
Decisión pendiente: Sunmi serie V2 o H10 (el adaptador de impresora lo aísla).

## 6. Panel
- P0: layout y componentes con datos simulados (ya hay prototipo).
- P1: tablero en vivo (20 caras, tanques, estado de conexión y sync).
- P2: ventas, reimpresión, turnos y cierres.
- P3: precios, reportes, configuración, sync.

## 7. Host maestro
- H0: esquema PostgreSQL, ingreso idempotente de eventos del POS.
- H1: sincronización de precios y configuración hacia estaciones (con confirmación).
- H2: consolidación de ventas, turnos y reportes multi-estación.
- H3: monitoreo de estaciones, usuarios y permisos.

## 8. Estrategia de pruebas
- Unitarias por módulo; pruebas de contrato (los ejemplos de las especificaciones son casos).
- Simuladores con fallos inyectados: cortes de red, mensajes duplicados o fuera de orden, respuesta tardía, reinicio.
- Pruebas de caos de 24 h antes de cada hito del POS.
- Banco de pruebas con Fusion real antes del piloto.

## 9. Riesgos y mitigación
| Riesgo | Mitigación |
|---|---|
| Esquemas FDC de Wayne distintos al estándar | Preguntas a Wayne en la semana 1; adaptador aislado |
| Fusion no admite POS y flota a la vez | Alternativa: el POS media toda la autorización de flota |
| Documentación bancaria tardía | Simulador y fase 4 al final del núcleo |
| e-CF: proveedor y contingencia sin definir | Interfaz `Fiscal` con adaptador; decidir antes de la fase 6 |
| Modelo de terminal Android sin confirmar | Interfaz de impresora y pruebas en ambos |
| Corte eléctrico o disco | WAL con `synchronous=FULL`, UPS, respaldos, reconciliación al arrancar |

## 10. Decisiones pendientes (con responsable)
1. Interfaz principal con el Fusion (FDC o Router) – Wayne.
2. Dos clientes simultáneos en el Fusion – Wayne.
3. Proveedor e-CF y contingencia – negocio/contabilidad.
4. Documentación AZUL y CardNET – bancos.
5. Modelo Android definitivo – compras.
6. Cantidad de estaciones del piloto y cuál va primero.

## 11. Hitos
| Hito | Contenido | Semana aprox. |
|---|---|---|
| M1 | Venta completa en simulador (fases 0–2) | 6–8 |
| M2 | App y panel operando contra POS real (fase 3 + A1–A3) | 9–11 |
| M3 | Tarjeta y flota (fases 4–5) | 13–16 |
| M4 | Fiscal, turnos, reportes (fase 6) | 16–19 |
| M5 | Piloto en estación (fase 7) | 20–23 |
Las semanas son estimaciones para un equipo pequeño y cambian según lo que respondan Wayne y los bancos.
