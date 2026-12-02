# Gestor de Estación de Servicio
Monorepo: POS de estación, app de terminal de pista, panel, host maestro y simuladores.

| Carpeta | Contenido |
|---|---|
| contratos | OpenAPI (terminal/panel ↔ POS), eventos (POS ↔ host), mensajes FCC de ejemplo |
| pos | Servicio central (Go, SQLite) |
| app-terminal | Android (Kotlin, Compose) |
| panel | Web (TypeScript) |
| host | Maestro (Go, PostgreSQL) |
| simuladores | FCC (FDC/Router), TG, terminal de tarjeta, terminal de flota |
| docs | Arquitectura, plan, preguntas a Wayne |

Orden: contratos y simulador primero; ver docs/PLAN_CONSTRUCCION.md.

## Estado (2 dic 2026)
- `simuladores/fcc`: simulador del Fusion (FDC) con pruebas.
- `pos`: conector FDC, máquina de estados, SQLite (WAL, synchronous=FULL), reserva atómica de cara, API HTTP. Pruebas de integración contra el simulador.
- `pos/internal/fcc`: interfaz `Conector` del Fusion; FDC es un adaptador. `pos/internal/router`: marco y conexión del Message Router (aún no vende).
- `herramientas/sonda`: sonda de laboratorio (solo lectura).

- `pos/internal/acceso`: usuarios con perfiles (Gerente, Asistente, Operario), PIN, terminales, sesiones y auditoría. Ver docs/PERFILES_Y_ACCESO.md.

Ejecutar pruebas: `cd pos && go test -race ./...`
Ejecutar POS contra el simulador: `./sim-fcc-linux-amd64 -escuchar 127.0.0.1:4710 &` y `./pos-linux-amd64 -fcc 127.0.0.1:4710`.
Primera vez: `./pos-linux-amd64 admin primer-gerente -nombre Ruben` y `admin nueva-terminal -nombre Panel -tipo panel`.

## Recuperación y reconciliación (implementado)
Al conectar y cada minuto el POS compara sus ventas con las transacciones del Fusion (por ReleaseToken):
venta terminada sin que el POS mirara → COLGADA con sus lecturas y bloqueada; autorización perdida → FALLIDA;
cobro interrumpido → se reintenta; transacciones sin dueño → tabla `huerfanas`.
Pendiente: cancelar autorizaciones no usadas (ver pregunta 19 a Wayne).
