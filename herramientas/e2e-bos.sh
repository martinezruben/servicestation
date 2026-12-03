#!/usr/bin/env bash
# Prueba de extremo a extremo del modo BOS: binario real del POS contra el host simulado (sin Fusion).
# Uso: herramientas/e2e-bos.sh   (compila con `make build`; usa puertos 18080 y 19000 en 127.0.0.1)
set -u
cd "$(dirname "$0")/.."
make build >/dev/null || { echo "FALLA: make build"; exit 1; }
T=$(mktemp -d); trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$T"' EXIT
POS=http://127.0.0.1:18080; HOST=http://127.0.0.1:19000
SECRETO="secreto-de-la-cadena-0123456789"; CLAVE_T="clave-terminal-pista-1"
echo -n k1 >"$T/clave"; echo -n "$SECRETO" >"$T/secreto"
fallos=0
ok()  { echo "  ok   $1"; }
mal() { echo "  FALLA $1"; fallos=$((fallos+1)); }
chk() { if [ "$2" = "$3" ]; then ok "$1"; else mal "$1 (esperado '$3', recibido '$2')"; fi; }
esperar() { # esperar "descripción" segundos comando...
  d=$1; n=$2; shift 2; for _ in $(seq "$n"); do if "$@" >/dev/null 2>&1; then ok "$d"; return 0; fi; sleep 1; done; mal "$d (no ocurrió en ${n}s)"; return 1; }
idx() { python3 -c 'import hmac,hashlib,sys;print(hmac.new(sys.argv[1].encode(),sys.argv[2].encode(),hashlib.sha256).hexdigest())' "$SECRETO" "$1"; }
sha() { python3 -c 'import hashlib,sys;print(hashlib.sha256(sys.argv[1].encode()).hexdigest())' "$1"; }
codigo() { curl -s -o "$T/r" -w '%{http_code}' "$@"; }
estado() { curl -s "$HOST/admin/estado"; }

bin/sim-host -clave k1 -estacion EST01 -intervalo 5 -escuchar 127.0.0.1:19000 >"$T/host.log" 2>&1 &
sleep 1
bin/pos -fcc 127.0.0.1:1 -db "$T/pos.db" -http 127.0.0.1:18080 -host-url "$HOST" -host-clave-archivo "$T/clave" \
  -host-secreto-pin-archivo "$T/secreto" -estacion EST01 >"$T/pos.log" 2>&1 &
sleep 1

echo "1. El POS arranca en modo BOS y nadie entra antes del primer directorio"
chk "login sin terminales" "$(codigo -X POST $POS/v1/sesion -H "X-Terminal-Key: $CLAVE_T" -d '{"pin":"1357"}')" 401

echo "2. El BOS publica perfil, usuario (PIN temporal) y terminal"
curl -s -X POST $HOST/admin/perfiles -d '{"nombre":"Cajero","permisos":["venta.crear","venta.cobrar"],"version":1}' >/dev/null
curl -s -X POST $HOST/admin/usuarios -d "{\"id\":\"u-1\",\"nombre\":\"Pedro\",\"perfil\":\"Cajero\",\"activo\":true,\"version\":1,\"pin\":{\"idx\":\"$(idx 1357)\",\"version\":1,\"temporal\":true}}" >/dev/null
curl -s -X POST $HOST/admin/terminales -d "{\"id\":\"t-1\",\"nombre\":\"Pista 1\",\"tipo\":\"pista\",\"activa\":true,\"clave_hash\":\"$(sha "$CLAVE_T")\",\"version\":1}" >/dev/null
hay_login() { [ "$(codigo -X POST $POS/v1/sesion -H "X-Terminal-Key: $CLAVE_T" -d '{"pin":"1357"}')" = 201 ]; }
esperar "el usuario del BOS entra con su PIN en la terminal del BOS (≤30 s)" 30 hay_login
TOK=$(jq -r .token <"$T/r")
chk "perfil del usuario" "$(jq -r .usuario.perfil <"$T/r")" CAJERO
chk "PIN temporal" "$(jq -r .usuario.pin_temporal <"$T/r" 2>/dev/null || jq -r .pin_temporal <"$T/r")" true
chk "permiso del perfil" "$(jq -r '[.permisos[]|select(.=="venta.cobrar")]|length' <"$T/r")" 1
chk "sin permisos de otros perfiles" "$(jq -r '[.permisos[]|select(.=="usuarios.administrar")]|length' <"$T/r")" 0
chk "terminal desconocida no entra" "$(codigo -X POST $POS/v1/sesion -H 'X-Terminal-Key: otra' -d '{"pin":"1357"}')" 401

echo "3. Administración local bloqueada (modo BOS)"
H=(-H "X-Terminal-Key: $CLAVE_T" -H "Authorization: Bearer $TOK")
chk "crear usuario local" "$(codigo -X POST $POS/v1/usuarios "${H[@]}" -d '{"nombre":"Otro","perfil":"OPERARIO","pin":"8642"}')" 403

echo "4. Cambio de PIN en el POS sube al BOS con versión y el BOS lo acepta"
chk "cambio de PIN" "$(codigo -X POST $POS/v1/sesion/pin "${H[@]}" -d '{"pin_actual":"1357","pin_nuevo":"2468"}')" 204
pin_v2() { estado | jq -e '[.usuarios[]|select(.id=="u-1")]|last|.pin.version==2' ; }
esperar "el BOS republica el usuario con PIN versión 2 (≤30 s)" 30 pin_v2
chk "el PIN viejo ya no entra" "$(codigo -X POST $POS/v1/sesion -H "X-Terminal-Key: $CLAVE_T" -d '{"pin":"1357"}')" 401
chk "el PIN nuevo entra" "$(codigo -X POST $POS/v1/sesion -H "X-Terminal-Key: $CLAVE_T" -d '{"pin":"2468"}')" 201
TOK=$(jq -r .token <"$T/r"); H=(-H "X-Terminal-Key: $CLAVE_T" -H "Authorization: Bearer $TOK")
chk "sesión viva" "$(codigo $POS/v1/sesion "${H[@]}")" 200

echo "5. Cambio de permisos del PERFIL en el BOS: lo ve la sesión abierta"
curl -s -X POST $HOST/admin/perfiles -d '{"nombre":"Cajero","permisos":["venta.crear"],"version":2}' >/dev/null
sin_cobrar() { codigo $POS/v1/sesion "${H[@]}" >/dev/null; [ "$(jq -r '[.permisos[]|select(.=="venta.cobrar")]|length' <"$T/r")" = 0 ]; }
esperar "la sesión pierde venta.cobrar sin volver a entrar (≤30 s)" 30 sin_cobrar

echo "6. El BOS da de baja al usuario: la sesión se cierra"
curl -s -X POST $HOST/admin/usuarios -d "{\"id\":\"u-1\",\"nombre\":\"Pedro\",\"perfil\":\"Cajero\",\"activo\":false,\"version\":3}" >/dev/null
cerrada() { [ "$(codigo $POS/v1/sesion "${H[@]}")" = 401 ]; }
esperar "la sesión del usuario dado de baja se cierra (≤30 s)" 30 cerrada
chk "no vuelve a entrar" "$(codigo -X POST $POS/v1/sesion -H "X-Terminal-Key: $CLAVE_T" -d '{"pin":"2468"}')" 401

echo "7. Auditoría y confirmaciones llegaron al BOS"
aud() { estado | jq -e '[.auditoria[].accion]|(index("PIN_CAMBIADO")!=null) and (index("USUARIO_BOS")!=null)'; }
esperar "la bitácora de accesos llegó al BOS (≤30 s)" 30 aud
sin_pend() { [ "$(estado | jq '.ultima_solicitud.cambios_pin|length // 0')" = 0 ]; }
esperar "no quedan cambios de PIN por confirmar (≤30 s)" 30 sin_pend

echo
if [ "$fallos" = 0 ]; then echo "E2E BOS: TODO OK"; else echo "E2E BOS: $fallos fallo(s). Logs del POS:"; tail -20 "$T/pos.log"; exit 1; fi
