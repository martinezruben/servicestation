# Registro de terminales (BOS → POS → terminal)

Regla: **solo una terminal registrada puede usarse**. Las terminales (apps de pista, cajas, navegador del panel) se crean en el **BOS**, no en el POS.

## Flujo
1. **BOS**: el administrador da de alta la terminal con nombre, tipo, **IP** y **dispositivo** (serial o ID que la propia terminal muestra en su pantalla de registro). No hay clave todavía. Baja al POS por `/v1/sync` (`terminales`, ver `contratos/sync-host.md`) y queda **Pendiente de registro**.
2. **POS** (Accesos → Terminales): el gerente pulsa **Registrar esta terminal** en la fila pendiente. El POS genera un **código de 6 dígitos** de un solo uso (vale 5 min, 5 intentos) y lo muestra en grande. (Primer panel, sin sesión: `bin/pos admin codigo-terminal -id T`, con acceso a la base.)
3. **Terminal**: en su pantalla *Registrar terminal* se escribe el código (entra solo al 6.º dígito) → `POST /v1/terminales/registro {dispositivo, codigo}`.
4. El POS comprueba: el dispositivo existe y está activo, **la IP de la petición es la registrada en el BOS (obligatoria)**, el código es el vigente. Si todo coincide **genera la clave** (`tk_…`), guarda solo su hash, cierra sesiones anteriores de esa terminal y devuelve la clave **una sola vez**; la terminal la guarda cifrada.
5. El POS sube al BOS `terminales_registradas` (`id`, `clave_hash`, `dispositivo`, `ip`, `registrada_en`) hasta recibir `ack_terminales`. La clave nunca viaja ni se teclea.

## Reglas
- **IP obligatoria en cada petición** (login y sesión): una terminal con IP en el BOS solo funciona desde esa IP (403 `IP_NO_COINCIDE`). Requiere IP fija o reserva DHCP. Terminales locales del modo autónomo (`nueva-terminal`) no tienen IP y no se limitan.
- **Dispositivo repetido** entre terminales: rechazado. Si el BOS cambia el dispositivo de una terminal, vuelve a **Pendiente** y su clave deja de valer. Si cambia solo la IP, sigue registrada y vale desde la IP nueva.
- **Volver a registrar** (app reinstalada, clave perdida): el gerente pulsa *Registrar de nuevo*; al completarse, la clave anterior y sus sesiones dejan de valer.
- Código: 6 dígitos aleatorios, guardado como HMAC (secreto local del POS), un solo uso, vence a los 5 min; a los 5 intentos fallidos se anula y hay que generar otro. Cada generación, registro y rechazo queda en la bitácora de accesos (que sube al BOS).
- Errores de `POST /v1/terminales/registro`: 404 `TERMINAL_NO_DADA_DE_ALTA`, 403 `IP_NO_COINCIDE`, 401 `CODIGO_INVALIDO`. Generar código: 409 `SIN_DISPOSITIVO` si la terminal no trae IP y dispositivo.
- Permiso para generar el código: `terminales.administrar` (gerente).
- Compatibilidad: un BOS puede seguir mandando `clave_hash` (terminal ya registrada o clave fijada por el BOS); si no trae IP no se limita por IP.

## Identificador de la terminal
- **App Android**: `serial:<serial>` si Android deja leerlo (Android 10+ lo exige privilegiado), si no `android:<ANDROID_ID>`. Se muestra en pantalla para copiarlo al BOS tal cual. *Sin probar en equipo; el ANDROID_ID cambia con un restablecimiento de fábrica.*
- **Panel (navegador)**: `web:<12 hex>` generado y guardado en este navegador; se muestra en la pantalla de clave **solo en modo BOS**; sin BOS (modo autónomo) el panel usa la clave `tk_…` de `pos admin nueva-terminal -tipo panel`. Se borra si se limpia el almacenamiento del navegador (habrá que dar de alta de nuevo).
