#!/usr/bin/env bash
# Pruebas de interfaz del panel: bin/pos + bin/sim-fcc + Playwright.
# Uso: herramientas/ui-panel/run.sh   (puertos 24710 y 28080 en 127.0.0.1; instala Playwright en herramientas/ui-panel/node_modules)
set -eu
cd "$(dirname "$0")/../.."
make build >/dev/null
T=$(mktemp -d); trap 'kill $(jobs -p) 2>/dev/null || true; rm -rf "$T"' EXIT
# PW_NO_INSTALL=1: usar el Playwright ya instalado (NODE_PATH). PW_CHROME=/ruta/chrome: usar ese Chrome/Chromium del sistema.
# Sin ninguno: npm ci y descarga de chromium (sin --with-deps: no todas las distribuciones lo soportan).
if [ -z "${PW_NO_INSTALL:-}" ]; then
  (cd herramientas/ui-panel && npm ci --no-audit --no-fund --silent)
  if [ -z "${PW_CHROME:-}" ]; then (cd herramientas/ui-panel && npx playwright install chromium >/dev/null); fi
fi
if curl -s -o /dev/null http://127.0.0.1:28080/v1/estado; then echo "FALLA: el puerto 28080 ya está en uso (¿otro bin/pos?)"; exit 1; fi
bin/sim-fcc -escuchar 127.0.0.1:24710 >"$T/fcc.log" 2>&1 &
bin/sim-tg -escuchar 127.0.0.1:20001 -bajo 2 >"$T/tg.log" 2>&1 &
sleep 1
SALIDA=$(bin/pos admin primer-gerente -nombre Ruben -db "$T/pos.db"); PIN=$(echo "$SALIDA" | sed -n 's/^PIN temporal: //p')
CLAVE=$(bin/pos admin nueva-terminal -nombre "Panel 1" -tipo panel -db "$T/pos.db" | sed -n 's/^Clave: //p')
bin/pos -fcc 127.0.0.1:24710 -db "$T/pos.db" -http 127.0.0.1:28080 -tg 127.0.0.1:20001 >"$T/pos.log" 2>&1 &
for _ in $(seq 20); do curl -s -o /dev/null http://127.0.0.1:28080/v1/estado && break; sleep 0.5; done
cd herramientas/ui-panel && node prueba.js http://127.0.0.1:28080 "$CLAVE" "$PIN"
