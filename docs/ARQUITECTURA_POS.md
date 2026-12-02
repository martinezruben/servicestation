# Arquitectura del POS de estación (servicio central local)

> Documento 1 de 2. El segundo es `ARQUITECTURA_APP_TERMINAL.md`.
> Lo marcado con **[CONFIRMAR]** depende de la documentación de Wayne, del proveedor de e-CF o del procesador de tarjetas, y no debe construirse por suposición.

## 1. Rol y principio rector

El POS es el **único dueño** del FCC (Wayne Fusion), de la TG y de la verdad operativa de la estación. Los terminales de pista (app Android) son **extensiones del POS**: piden acciones, reciben eventos e imprimen. **Ningún terminal habla con el FCC, con la TG ni con el host.**

Consecuencias:
- Un solo punto toma decisiones (reservar un surtidor, autorizar, cobrar). Dos terminales nunca compiten por la misma cara.
- El FCC solo ve una conexión de POS, que es la que él espera.
- Toda acción queda auditada con terminal, operario y hora.

```
 Terminales Android (N)         POS de estación (Mac mini)                 Externos
┌──────────────────┐   TLS    ┌────────────────────────────┐  IFSF/TCP  ┌───────────┐
│ App de pista     │◄────────►│ API de terminales          │◄──────────►│ FCC Fusion│
│ (cliente delgado)│  WS+REST │ Motor de ventas (máquina   │            └───────────┘
└──────────────────┘          │  de estados + reservas)    │  TCP 10001 ┌───────────┐
┌──────────────────┐          │ Conector FCC               │◄──────────►│ TG TLS-3/4│
│ Panel de estación│◄────────►│ Conector TG                │            └───────────┘
│ (web)            │          │ Pagos · Fiscal · Impresión │  HTTPS     ┌───────────┐
└──────────────────┘          │ Sync con host (outbox)     │───────────►│ Host maestro
                              │ Base de datos local        │            │ e-CF · procesador
                              └────────────────────────────┘            └───────────┘
```

## 2. Componentes

| Componente | Responsabilidad |
|---|---|
| **Conector FCC** | Cliente IFSF FDC (**[CONFIRMAR]** versión y mensajes con Wayne). Lee configuración (caras, mangueras, productos, precios, tanques), autoriza, bloquea, recibe estados y transacciones, lee totalizadores. Reconexión con backoff y heartbeat. |
| **Conector TG** | Adaptador por modelo (TLS-350 y TLS-450 tienen comandos distintos). Lee niveles, agua, temperatura y alarmas por polling. Si no responde, el dato se marca **sin datos**, nunca se muestra el último valor como actual. |
| **Motor de ventas** | Máquina de estados de cada venta (sección 4). Reserva de caras, expiración, idempotencia. |
| **API de terminales** | REST para comandos y WebSocket para eventos en vivo. Autenticación por dispositivo y por operario. |
| **Pagos** | Efectivo, tarjeta (integración con el procesador, **[CONFIRMAR]**), crédito de cliente y flota. Nunca guarda el número completo de tarjeta, solo token y referencia. |
| **Fiscal** | Emisión del e-CF (E32 consumo, E31 crédito fiscal), numeración, firma, envío y reintentos. **[CONFIRMAR]** si se firma en la estación o con un proveedor certificado por la DGII. |
| **Impresión** | Genera el contenido del comprobante. Imprime el terminal que cobró; el POS guarda copia lógica. |
| **Sync con host** | Cola de salida transaccional (outbox). Ventas, cierres, medidas y eventos suben; precios, clientes, flotas y configuración bajan. |
| **Panel de estación** | UI web local: caras, tanques, turnos, cuadre, reportes, estado de conexiones. |
| **Observabilidad** | Logs estructurados, métricas, alertas, auditoría. |

## 3. Datos

Base de datos local (PostgreSQL, o SQLite en modo WAL si se quiere algo más liviano). **Todo se escribe aquí primero.**

Tablas principales:
- `terminal` (id, nombre, huella del dispositivo, estado, última señal)
- `operario` (id, nombre, pin_hash, activo)
- `sesion_operario` (terminal, operario, inicio, fin)
- `cara`, `manguera`, `producto`, `tanque` (copiados del FCC, solo lectura)
- `precio` (producto, valor, vigente_desde, origen)
- `venta` (id, cara, manguera, producto, método_pago, límite, estado, terminal, operario, fcc_tx_id, lectura_inicial, lectura_final, volumen, monto, creada, cerrada)
- `venta_evento` (venta, estado_anterior, estado_nuevo, hora, actor): historial inmutable
- `cobro` (venta, método, referencia, token, estado)
- `comprobante` (venta, tipo, e-NCF, estado_dgii, pdf_url, impreso_en, reimpresiones)
- `turno`, `cuadre`
- `outbox` (id, tipo, payload, intentos, enviado_en)
- `auditoria` (actor, acción, objeto, hora, detalle)

Reglas:
- `fcc_tx_id` tiene restricción **única**: una transacción del FCC nunca se guarda dos veces.
- Cada venta guarda la lectura del totalizador al inicio y al final. Lectura final menos inicial debe igualar el volumen, con una tolerancia pequeña. Si no cuadra, se marca como anomalía.

## 4. Máquina de estados de una venta

```
CREADA → AUTORIZANDO → AUTORIZADA → ABIERTA → DESPACHANDO → COLGADA → COBRANDO → IMPRIMIENDO → CERRADA
              │             │          │            │            │          │
              └─ FALLIDA    └─ EXPIRADA└─ CANCELADA └─ EN_HOLD   └─ SIN_MONTO (0 gal → se cancela)
                                                                  └─ COBRO_FALLIDO (reintento / efectivo)
```

- **AUTORIZANDO:** el POS pide la preautorización al FCC. Hasta recibir confirmación, la cara está reservada pero no abierta.
- **AUTORIZADA:** el FCC aceptó. Corre un temporizador de expiración configurable. Si nadie levanta la manguera, se libera y se avisa al terminal.
- **ABIERTA / DESPACHANDO:** el FCC reporta manguera levantada y volumen en curso. El POS reenvía el avance a terminal y panel.
- **COLGADA:** el FCC entrega la transacción final. El POS la guarda con su lectura final **antes** de confirmarla al FCC.
- **COBRANDO:** se cobra el monto **real** despachado, no el preautorizado.
- **IMPRIMIENDO:** el POS emite el e-CF y envía el comprobante al terminal. La venta pasa a CERRADA cuando el terminal confirma la impresión, o cuando vence el plazo y queda marcada como **pendiente de impresión** (se puede reimprimir).
- Toda transición se registra en `venta_evento`.

## 5. Contrato con los terminales

Seguridad:
- Cada terminal se **registra una vez** (alta por administrador) y recibe un certificado o token de dispositivo. La comunicación va por TLS, idealmente con mTLS.
- El PIN de 4 dígitos autentica al **operario** en ese terminal. El POS guarda solo el hash con sal y limita los intentos fallidos (por ejemplo, bloqueo temporal tras 5).
- Un PIN solo no basta: sin dispositivo registrado, no hay acceso.

Comandos (REST, idempotentes con `request_id`):
- `POST /sesion` (PIN) · `DELETE /sesion`
- `GET /caras/disponibles` · `GET /precios`
- `POST /ventas` (cara, producto, método, monto o límite, comprobante) → reserva y preautoriza
- `DELETE /ventas/{id}` (cancelar mientras esté AUTORIZADA)
- `POST /ventas/{id}/cobro` (datos de pago según método)
- `POST /ventas/{id}/impresion-confirmada`
- `GET /ventas/ultima` · `POST /ventas/{id}/reimprimir` · `POST /ventas/{id}/enviar-correo` · `GET /ventas/{id}/qr`

Eventos (WebSocket, con número de secuencia):
- `venta.estado`, `venta.avance` (monto y volumen), `cara.estado`, `precios.actualizados`, `conexion.estado`.
- Al reconectar, el terminal pide los eventos desde su último número de secuencia, o directamente el estado actual de su venta en curso.

Idempotencia: repetir un comando con el mismo `request_id` devuelve el resultado original. Un doble toque o un reintento por mala red no genera dos preautorizaciones.

## 6. Concurrencia y reservas

- La reserva de cara es una operación atómica en la base de datos: la primera en llegar gana, la otra recibe "cara no disponible".
- Mientras una cara está reservada, el panel y los demás terminales la ven ocupada con el nombre del terminal.
- Una venta preautorizada **pertenece a su terminal**. Otro terminal no puede cobrarla, salvo traspaso explícito autorizado por un supervisor desde el panel.
- Si un terminal se cae a mitad de venta, el despacho **no se interrumpe**: el POS completa la venta y la deja en "por cobrar". Cualquier terminal autorizado por supervisor, o el panel, puede cobrarla.

## 7. Resiliencia

| Falla | Comportamiento |
|---|---|
| Se cae el enlace con el FCC | El POS reintenta con backoff. Las caras salen de "disponibles" para los terminales. Al volver, **reconcilia** estados y recupera transacciones pendientes antes de aceptar órdenes. |
| Se cae la TG | Solo afecta la vista de tanques. Las ventas siguen. Alarma al supervisor. |
| Se cae internet o el host | La estación opera normal. Todo queda en el outbox y sube después, en orden. |
| Se cae el POS (proceso) | Reinicio automático por `launchd`. Al arrancar, reconstruye el estado desde la base y consulta al FCC antes de aceptar comandos. |
| Se va la luz | UPS con apagado ordenado. Base con journaling. Arranque automático al volver. |
| Terminal sin red | La app no puede iniciar ventas nuevas. Una venta ya autorizada sigue despachándose en el FCC y el POS la termina. |
| Cobro con tarjeta falla | La venta queda en COBRO_FALLIDO. El operario reintenta o cambia a efectivo. Nunca se pierde el despacho. |
| e-CF no se puede emitir | Se entrega un comprobante provisional y el e-CF se reintenta desde una cola. Se alerta si pasa el plazo. **[CONFIRMAR]** reglas de contingencia de la DGII. |
| Anomalía de lectura | Se marca la venta y se avisa al supervisor. No bloquea el cierre, pero aparece en el cuadre. |

Punto único de falla: un solo Mac mini lo es. En estaciones grandes se recomienda un segundo equipo en espera o, como mínimo, respaldo local en un segundo disco y respaldo en la nube.

## 8. Mac mini: despliegue

- Servicio con **launchd** (reinicio automático).
- Activar el arranque automático tras un corte de energía y desactivar el reposo.
- UPS con apagado ordenado.
- FileVault apagado o bien gestionado: con él el equipo pide clave en cada arranque y queda detenido tras un corte.
- Actualizaciones de macOS controladas, fuera del horario de pista.
- Red de pista separada de la red de oficina. El FCC y la TG no se exponen a internet.
- IP fija para el POS, el FCC y la TG. Acceso remoto por VPN.
- Binario compilado para arm64 (Go o Swift).

## 9. Seguridad

- Red de pista aislada. Reglas de firewall que permiten solo POS↔FCC, POS↔TG y POS↔terminales.
- Roles: operario (solo su terminal), supervisor, administrador.
- Secretos y certificados en el llavero del sistema, no en archivos de texto.
- Auditoría inmutable de acciones sensibles: bloqueos, reimpresiones, traspasos, cambios de precio, cierres.
- PCI: el POS y los terminales nunca almacenan el PAN ni el CVV. **[CONFIRMAR]** el alcance con el procesador.

## 10. Observabilidad

- Logs estructurados con `venta_id`, `terminal_id` y `request_id` en cada línea.
- Métricas: latencia al FCC, reconexiones, tamaño de la cola de sync, ventas por estado, errores de cobro, tiempo hasta la impresión.
- Alertas por correo o WhatsApp: FCC caído, TG caída, outbox atrasado, terminal sin señal, anomalía de lectura, tanque bajo.
- Panel de salud con indicadores de FCC, TG, internet, host y cada terminal.

## 11. Pruebas

- **Simulador de FCC** (caras, preautorizaciones, despachos, caídas de enlace, mensajes cortados y duplicados) y simulador de TG. Sin ellos no se prueba nada de lo anterior sin tocar la estación real.
- Pruebas de concurrencia: dos terminales eligiendo la misma cara.
- Pruebas de caos: cortar el enlace en cada estado de la venta y verificar que no se pierde ni se duplica ninguna transacción.
- Piloto en una sola estación antes de desplegar al resto.

## 12. Fases

1. Documentación de Wayne, equipo de prueba y simulador.
2. Conector FCC: configuración, estados, autorizar, bloquear, transacciones.
3. Motor de ventas y API de terminales.
4. Pagos y fiscal.
5. TG, turnos, cuadre y panel.
6. Sync con host.
7. Endurecimiento, monitoreo y piloto.

## 13. Pendientes por definir

- Versión exacta del protocolo IFSF FDC y mensajes que soporta el Fusion de cada estación.
- Procesador de tarjetas y modelo de cobro (en el terminal o por el POS).
- Proveedor de e-CF y modo de contingencia.
- Qué pasa con una venta autorizada si el POS cae mucho tiempo: estado seguro del FCC.
- Política de expiración de la preautorización.
- Modelo de TG de cada estación y versión de firmware.

## 14. Tecnología recomendada

| Pieza | Elección | Motivo |
|---|---|---|
| Servicio POS | **Go** | Un solo binario para arm64, bajo consumo, muy buen manejo de muchas conexiones (terminales por WebSocket, FCC y TG por TCP). Alternativas: .NET o Kotlin/JVM, más pesados. |
| Base local | **SQLite en modo WAL** | Sin servidor aparte que se caiga, se recupera sola tras un corte de luz, y el volumen de escritura de una estación es muy bajo. |
| Panel de estación | **TypeScript** (Vue o React), servido por el propio POS | Una sola pieza que instalar y actualizar. |
| Host maestro | **Go** + **PostgreSQL** | Recibe varias estaciones y hace reportes consolidados. |
| Simuladores de FCC y TG | **Go** | Reutilizan el código de los conectores. |
| Servicio del sistema | **launchd** | Reinicio automático. |

Reglas para SQLite en la estación:
- `journal_mode=WAL` y `synchronous=FULL`.
- **Un solo proceso escribe** en la base: el POS. Nadie más la abre en escritura.
- Respaldo continuo a un segundo disco y a la nube, y prueba periódica de restauración.
- Si más adelante se necesitan reportes pesados o varios procesos escribiendo, migrar a PostgreSQL local. Por eso el acceso a datos va detrás de una capa propia.

Contrato único: la API REST se define en **OpenAPI** y los eventos en un esquema versionado, en un solo repositorio. La app, el panel y el POS se generan y prueban contra ese mismo contrato. Toda versión nueva del contrato debe seguir funcionando con la app anterior mientras haya terminales sin actualizar.

## 15. Pagos con terminales de tarjeta (AZUL, CardNET)

**El POS inicia el cobro, no la app.** La app solo muestra el estado.

Flujo:
1. El FCC cierra el despacho y el POS guarda la venta con el monto **real** y la lectura final.
2. La venta pasa a `COBRO_EN_TERMINAL`. El POS envía el monto al terminal de pago con un identificador único (el id de la venta).
3. El cliente tapea, inserta o desliza la tarjeta en el terminal.
4. El POS recibe la respuesta: aprobada, rechazada o cancelada.
5. Solo si es aprobada, emite el e-CF y envía a imprimir.

Estructura:
- Módulo `Pagos` con una interfaz común: `cobrar`, `cancelar`, `consultar`, `anular`. Un adaptador por adquirente: `PagoAzul`, `PagoCardnet`. Agregar otro no toca el motor de ventas.
- El POS guarda solo: referencia, código de aprobación, últimos 4 dígitos y marca. **Nunca** el número de tarjeta.
- **[CONFIRMAR]** con cada banco: si existe API para iniciar el cobro desde software (red local o Bluetooth), si admite preautorización (retener y capturar) o solo venta directa, cómo se consulta y se anula una transacción, y los requisitos de certificación para gasolineras.

Resultado incierto (el caso más peligroso):
- Si la red cae o se agota el tiempo **después** de enviar el monto, el POS **no reenvía el cobro**. Primero consulta al terminal o al adquirente.
- Mientras tanto la venta queda en `COBRO_INCIERTO`, visible para el supervisor y bloqueada para reintentos.
- Si el cobro existe, se continúa. Si no existe, se permite reintentar o cambiar a efectivo.
- Cada cobro lleva el id de la venta como llave de idempotencia.
- Cada turno se concilia el cierre de lote del terminal contra los cobros guardados por el POS.

Ubicación del terminal físico (decisión de negocio):
- Un terminal por isla o zona, conectado al POS por la red local.
- Un terminal pareado a cada equipo del operario (Bluetooth o Wi-Fi).
- Cobro NFC en el propio equipo del operario, si el banco lo permite en gasolineras.

Estados nuevos en la máquina de ventas: `COBRO_EN_TERMINAL`, `COBRO_INCIERTO`, `COBRO_RECHAZADO`.

## 16. Terminal de flota con paso directo al FCC

Hay pagos de flota en los que un **terminal de flota** habla con el FCC y gestiona él mismo la transacción hasta terminarla. El POS no puede ignorarlo, porque seguiría siendo el dueño de la estación. La solución es una **delegación controlada**.

Principio: el terminal de flota **no tiene acceso libre al FCC**. El POS le abre una "puerta" para una cara concreta, durante un tiempo limitado, y con un identificador que permite reconocer después esa transacción como suya.

Flujo:
1. El operario elige **Flota** como forma de pago, junto con la cara y el producto.
2. El POS crea la venta con tipo `DELEGADA_FLOTA`, reserva la cara y genera un **token de delegación** (id de la venta, cara, terminal de flota, vencimiento).
3. El POS informa al terminal de flota (o lo habilita en el FCC) que puede operar sobre **esa cara únicamente**. Cualquier otra cara sigue cerrada para él.
4. El terminal de flota autoriza y el FCC despacha. El POS **observa** los eventos del FCC sobre esa cara y los asocia a la venta por el token.
5. El terminal de flota termina su gestión (validación de tarjeta, odómetro, límites, confirmación).
6. El POS recibe la transacción final del FCC, la **marca con el id de la venta**, guarda la lectura final y cierra la delegación.
7. El POS emite el e-CF, registra el consumo de flota y envía a imprimir.

Marcado de la transacción (para poder rastrearla si algo falla):
- Cada venta delegada lleva un id propio del sistema (`venta_id`) y el token.
- Si el FCC permite adjuntar una referencia a la autorización o a la transacción, se usa para que el id viaje con ella. **[CONFIRMAR]** con Wayne qué campos admite el protocolo.
- Si no lo permite, el POS asocia por **cara, manguera, ventana de tiempo y número de secuencia** de la transacción del FCC. Es menos fuerte; se refuerza con la lectura del totalizador al abrir y al cerrar.
- La delegación se guarda como registro en `delegacion` (venta, cara, terminal, token, abierta, vence, estado).

Controles:
- Una cara delegada no puede ser tomada por ningún otro terminal ni preautorizada por el POS. Está `RESERVADA_FLOTA`.
- La puerta **expira**. Si nadie opera en el tiempo definido, se cierra y la cara se libera.
- Solo se permite un terminal de flota por cara y una delegación por cara.
- Se limita producto y monto máximo cuando el protocolo lo permite.

Fallas y qué hace el sistema:

| Falla | Comportamiento |
|---|---|
| El terminal de flota no responde o la delegación expira | La puerta se cierra. La cara se libera. Se avisa al operario. |
| El terminal de flota autoriza pero se cae a mitad del despacho | El despacho no se interrumpe. El POS completa la venta desde el FCC y la deja en `FLOTA_PENDIENTE_CONFIRMAR`. El supervisor concilia con el proveedor de flota. |
| Transacción del FCC en una cara **sin delegación abierta** | Se registra como **huérfana**, se alerta al supervisor y se bloquea el cierre de turno hasta resolverla. |
| Dos transacciones sobre una misma delegación | La segunda queda como huérfana. Nunca se fusionan. |
| El FCC reporta la transacción pero el terminal de flota no confirma | La venta queda marcada para conciliación. No se cobra a nadie por duplicado. |
| El POS cae durante la delegación | Al volver, consulta al FCC y reconstruye: delegaciones abiertas, transacciones pendientes, caras ocupadas. Cierra las que corresponda. |
| Intento de usar el terminal de flota en otra cara | El POS no le abre la puerta y el evento queda auditado. |

Conciliación de flota:
- Cada turno se compara lo consumido según el terminal de flota contra lo guardado por el POS por delegación: monto, galones y cantidad de ventas. Las diferencias se muestran al supervisor.
- Preguntas abiertas **[CONFIRMAR]**: si el Fusion admite que un tercero opere sobre él al mismo tiempo que el POS, o si hay que pasar por su módulo de flota. La ficha del Fusion lista las capacidades de flota como un **opcional**; hay que verificar si cada estación lo tiene.

## 17. Hallazgos del manual del Fusion (WU018990 Rev 07, software 5.9.1)

Fuentes: *Fusion Forecourt Programming* (200 páginas, feb 2022) y el folleto comercial *Wayne Fusion*. **El manual describe configuración y operación; no trae la especificación de mensajes IFSF FDC.** Eso sigue pendiente (sección 18). Todo valor "propuesto" debe validarse con Wayne.

### 17.1 Protocolos que el Fusion ofrece a un POS externo
IFSF FDC (sección 2.1.23), WayneLink (2.1.44, TCP 5100 por defecto), emulación PIE, FuelPosExchange (Tokheim), FileExchange, CEM XML. **Se mantiene IFSF FDC** como protocolo de este POS. WayneLink queda como alternativa si Wayne lo recomienda, pero el manual tampoco incluye su especificación.

### 17.2 Parámetros del módulo IFSF FDC que condicionan el diseño

| Parámetro (manual) | Por defecto | Propuesto | Por qué importa |
|---|---|---|---|
| FDC Server port | 4710 | 4710 | El POS se conecta a este puerto del Fusion. |
| HB Port (canal IFSF-TCP) | 3486 | 3486 | Puerto de latidos. El POS debe enviar heartbeat y recibir el del Fusion. |
| Heartbeat timeout / repeats | 10 s / 3 | 10 s / 3 | Con 3 latidos perdidos el Fusion declara al POS **desconectado** (unos 30 s). El POS debe reconectar y reconciliar antes de aceptar órdenes. |
| Encryption enabled / Passphrase | TRUE / "Generic" | TRUE / frase propia por estación | Los mensajes viajan **cifrados**. Hay que conocer el algoritmo (viene en la especificación de Wayne) y cambiar la frase por defecto. |
| FDC interface version | 01.00 | A confirmar (00.05, 00.07 o 01.00) | Cada versión cambia los mensajes. Fijar una versión por estación. |
| Current fuelling status | **NO** | **YES** | Con NO, el Fusion solo informa la venta al terminar. Para ver el monto y los galones **en vivo** en el terminal y el panel, debe estar en YES. |
| Local generation of release token | YES | **NO** | El manual indica que un POS de venta de combustible no funciona bien con YES: este POS maneja las transacciones por sí mismo. |
| Hide Authorized status | NO | NO | Igual que el anterior: no ocultar el estado Autorizado. |
| Special configuration | DISABLED | DISABLED | FPOS es solo para cuando **no hay** POS externo. |
| Consent Mode | NO | A definir | Con YES, las ventas iniciadas en el exterior (por ejemplo flota en un OPT) requieren aprobación del cajero. Ver 17.6. |
| XML log | NONE | NORMAL en piloto | Registra los mensajes entre POS y Fusion. Muy útil al depurar. |

El Fusion también define un *Controller ID* del canal IFSF-TCP. El manual recomienda dejarlo en 1.

### 17.3 Modos de servicio y preautorización
- Cada surtidor tiene un modo de autorización (2.1.38): **FULL SERVICE** (autoriza solo al levantar la manguera) o **SELF SERVICE** (debe autorizarlo un terminal de pago, el operario en la consola o un POS de terceros). **El POS debe tener las caras en SELF SERVICE.**
- Los modos de combustible IFSF (2.3.6) se definen en un archivo JSON con: `auth_type` (true = full service, false = self service), `buffers`, `max_auth_time`, `min_guard_time`, `min_money`, `min_volume`. El POS pide el cambio de modo por su `id`.
- **Buffers de ventas sin pagar** (por defecto **2** por cara): al llegar al límite el surtidor **no despacha** hasta que se pague o libere una venta. El manual indica que, con POS externo, este valor debe coincidir con el del POS.
  - Consecuencia para el diseño: **si el POS se cae y no libera las ventas, las caras se bloquean solas** tras 2 ventas. Al volver, el POS debe liberar primero las transacciones pendientes.
  - El manual contempla "Auto clear" y "Maximum pending sale time" como respaldo; deben decidirse con el cliente (¿se acepta que el Fusion pague solo con tipo "no pagado"?).
- **Process zero sale** (por defecto YES): debe quedar en YES para que las preautorizaciones canceladas o sin despacho lleguen al POS. Alimenta los estados `EXPIRADA` y `SIN_MONTO`.
- **Retries for auth/preset** (por defecto 3): cuántas veces se puede levantar y devolver la manguera sin despachar antes de cancelar la preautorización en el Fusion.
- **Authorization timeout** (por defecto **0 = sin límite**): hay que fijar un valor por surtidor. Así la preautorización también **expira en el Fusion** y no solo en el POS. Ambos tiempos deben coincidir. Lo mismo aplica a *Transaction timeout*, *In-progress delivery timeout* y *Overall transaction timeout*.
- Mínimos y máximos de venta: el manual recomienda un volumen mínimo de **0.001** (por defecto 0.100) y, para surtidores Gilbarco, un volumen máximo de **990 o menos** (por defecto 40000).

### 17.4 Configuración regional y formato de números
- Moneda por defecto: DOLLAR / $ / USD. **Hay que cambiarla a pesos dominicanos** (DOP) en cada estación, además del código de país y la zona horaria.
- Los decimales de monto, volumen y precio (opciones "Amount/Volume/PPU decimal option") se definen en el Fusion. **El POS debe leerlos y parsear con esos decimales**; no asumir 2 decimales.
- Fecha: formato por defecto dd/mm/yyyy.

### 17.5 Lecturas (totalizadores), precios y turnos
- El Fusion lleva **totalizadores por surtidor y por grado** y los muestra en reportes. Por surtidor existe *Totalizer Update Time*: el tiempo que el Fusion espera la actualización electrónica del totalizador si no se actualizó al terminar la venta. **Ajustarlo** para que la lectura final por venta sea fiable (sección 3 de este documento).
- **Cómo el POS obtiene el totalizador por protocolo no aparece en el manual.** [CONFIRMAR en la especificación IFSF.]
- Precios: el Fusion maneja cambios de precio programados, con retrasos al subir o bajar, letreros de precio y un tiempo máximo para aplicarlos en los surtidores (por defecto 10 min). Un cambio de precio hecho desde un POS externo **no** pasa por la advertencia de "delta" de la consola. El POS debe confirmar que los precios quedaron aplicados en las caras antes de darlos por vigentes.
- Turnos y cierre de día del Fusion (2.1.39): solo deben configurarse si el Fusion genera los reportes. **Este sistema genera el cuadre**, así que se recomienda dejar los cierres automáticos del Fusion deshabilitados y usar los reportes del Fusion (ventas por surtidor, totalizadores, conciliación de combustible) solo para **comparar**.
- Las **ventas no controladas** (despachos sin autorización del POS) aparecen en un reporte propio del Fusion. En este diseño equivalen a la transacción **huérfana**: se alerta y se bloquea el cierre de turno.

### 17.6 Flota, terminales exteriores y tipos de pago
- El Fusion puede autorizar ventas con **tags** (vehículo, conductor, operario). *Fleet Manager* define el tipo de pago asignado a una venta autorizada con tag. *Multiple Authorization* exige un mínimo de 1 a 3 tags antes de permitir el despacho.
- Soporta terminales exteriores (OPT) y lectores de varios fabricantes (Orpak, CAT, CRIND, IXPay, VeriFone, ViperPay). El folleto indica que el modelo **Fusion 6000 procesa pagos con tarjeta de forma separada del POS**.
- Los tipos de pago se agrupan en CASH, Credit Card, **Fleet**, POS e Irrecoverable. El manual advierte que solo hace falta crear tipos de pago si el Fusion trabaja **sin POS externo**.
- **Consecuencia para la delegación de flota (sección 16):** hay dos formas posibles de implementarla y hay que elegir con Wayne y el proveedor de flota:
  1. **Delegación por el POS** (como se describió): el POS abre la puerta y marca la transacción.
  2. **Venta iniciada en el exterior** (un OPT o lector de tag autoriza dentro del Fusion). Con *Consent Mode* en YES, el POS recibe la solicitud y la aprueba o rechaza; la transacción llega con tipo de pago de flota.
  - En ambas, la verificación de que el Fusion **admite varios clientes de autorización a la vez** sigue pendiente.
- El **modelo del Fusion** (1000, 3000 o 6000) cambia lo que puede hacer. Hay que registrar el modelo de cada estación.

### 17.7 Tanques y TG
- El Fusion tiene sus propios tanques (capacidad, altura, producto, tablas de calibración) y *conexiones de tanque* (individual, selectable o manifolded, hasta 6 tanques). La integración con TG va por otro manual (WU008823).
- WayneLink puede enviar datos de tanque al POS. **Este diseño mantiene la lectura directa de la TG por IP** (sección 2). Cuidar que solo **un** proceso sondee la TG, para no causar contención.
- Los productos y tanques se **leen** del Fusion como referencia, sin modificarlos desde el POS.

### 17.8 Operación y red
- El Fusion tiene **2 puertos Ethernet** y 6 puertos seriales. Se recomienda dedicar un puerto a la red de pista, donde solo estén el Fusion, el POS y la TG.
- Cambiar las **credenciales por defecto** de la consola del Fusion en cada estación. El manual las documenta, así que cualquiera con el manual las conoce.
- Los cambios de configuración exigen **Apply Configuration** y algunos reinicios. Programarlos fuera del horario de pista y registrarlos en la auditoría.
- Respaldo y restauración de configuración (Apéndice B): incluirlo en el procedimiento de cada estación.

## 18. Especificaciones recibidas: qué confirman y cómo cambian el conector

Documentos analizados: Wayne "3rd Party Interface – Message Routing System" v1.33, IFSF Part 3.27 "FDC POS Standard Interface" v01.01, IFSF 3.19 (POS–EPS), 2-03 (REST, borrador) y 2.01 (LonWorks, no aplica), y el manual de servicio iGEM2.

### 18.1 Dos interfaces posibles hacia el Fusion
| | Message Router de Wayne | IFSF FDC (XML) |
|---|---|---|
| Puerto | TCP 3011 | TCP 4710 (configurable); heartbeat UDP 3486 |
| Formato | ASCII con pipes: `len|crypt|2|user|tipo|evento|dest|orig|PARAM=valor|^` | XML con marco: longitud 32 bits + hash MD5 opcional + XML |
| Seguridad | XOR simple (máscara 0xAB, +9 por byte): ofuscación, no seguridad real | Autenticación MD5 con passphrase; SSL/IPsec aparte |
| Vivo | ECHO cada 150 s; el Fusion cierra a los 360 s | FDCReady/POSReady cada 10 s, 3 repeticiones (30 s) |
| Suscripción | Sí: eventos por comodín (`EVT_PUMP_*`) | Mensajes no solicitados al estar logueado |

**Decisión propuesta:** el conector principal usa IFSF FDC (estándar, ya configurado en la estación), con una interfaz `FccConnector` y un segundo adaptador para el Message Router. El Router aporta cosas que el FDC estándar no trae: marcas de venta (atributos), totalizadores iniciales/finales dentro de cada venta, consulta de ventas por surtidor, cambio de precios programado y turnos del Fusion. Se decide con Wayne cuál queda como principal; ambos son compatibles con la misma máquina de estados del POS.

### 18.2 Flujo de venta confirmado (IFSF FDC, sección 16)
1. Esperar surtidor en CALLING (o autorizar por adelantado).
2. `AuthoriseFuelPoint` con `MaxTrxAmount`/`MaxTrxVolume`, `FuelMode`, `ReleasedProducts`, **`ReleaseToken`** y `LockFuelSaleTrx=true`.
3. El Fusion emite `FPStateChange` (confirma) y luego `FuelSaleTrx` con el mismo `ReleaseToken`.
4. `LockFuelSaleTrx` (o ya viene bloqueada), procesar el cobro, `ClearFuelSaleTrx`.

Consecuencias para el diseño:
- **El `ReleaseToken` resuelve el marcado de la transacción**: el POS lo genera igual a su id de venta y lo recupera en `FuelSaleTrx`. Sirve para la delegación a flota y para detectar transacciones huérfanas tras una caída. Falta confirmar longitud y caracteres permitidos.
- `ReserveFuelPoint`/`FreeFuelPoint` reservan el surtidor para un cliente mientras envíe heartbeat; si cae, el Fusion lo libera solo. Sirve para la **reserva atómica de cara** y para que el terminal de flota no choque con el POS.
- El bloqueo de transacción (`LockFuelSaleTrx`) es por cliente: si el POS cae, el Fusion desbloquea y avisa a los demás. El POS al arrancar debe pedir `GetAvailableFuelSaleTrxs` y reconciliar.
- Varios clientes pueden estar logueados a la vez (`ApplicationSender` + `WorkstationID`). Esto **responde la duda del terminal de flota**: es posible a nivel de protocolo; falta confirmar la política de bloqueo del Fusion en su configuración.
- Equivalente en el Router: `REQ_PUMP_PRESET` / `REQ_PUMP_AUTH` con `LID` (id de bloqueo), `PAY_PID` y `PAY_IN` (información de pago que viaja en la transacción), y `REQ_PAYMENT_CLEAR_SALE` con atributos (`InvoicedBy=POS1~...`) para marcar quién la cobró.

### 18.3 Estados y errores
- Estados del surtidor (FDC): CLOSED, READY, REQUESTED/CALLING, AUTHORISED, STARTED, FUELLING, SUSPENDED_*; en el Router: CLOSED, ERROR, IDLE, CALLING, AUTHORIZED, STARTING, FUELLING, PAUSED, más CONSENT_NEED. Se mapean a nuestros estados del panel.
- `OverallResult` (formato) se separa de `ErrorCode` (resultado real). Códigos útiles: `ERRCD_MAXSTACKLIMIT` (buffer de ventas sin cobrar lleno), `ERRCD_TRANSLOCKED`, `ERRCD_NORESTRANS`, `ERRCD_DEVLOCK`, `ERRCD_DEVOFFL`, `ERRCD_NOTRANS`. Cada uno tiene una acción en la tabla de resiliencia.
- El FDC **no sincroniza peticiones**: el POS lleva su propio número de request y reintenta con idempotencia.

### 18.4 Totalizadores, ventas y precios
- Router: `REQ_PUMP_GET_TOTALS` (por manguera), `EVT_PUMP_TOTALIZER_UPDATE` (se emite en cada cambio, incluida venta no controlada al volver en línea), y cada venta trae volumen/dinero inicial y final (`IVO/FVO/IM/FM`). Esto **cubre la lectura inicial y final por transacción** sin consultas extra.
- FDC: `GetTotals`. Precios: `ChangeFuelPrice` / `GetModeTable`; Router: `REQ_PRICES_SET_NEW_PRICE_CHANGE` con fecha/hora y evento de aplicado.
- Tipos de venta: 0 no controlada, 1 regular, 2 prueba de surtidor. Las no controladas se registran y alertan; las de prueba se marcan con `REQ_PAYMENT_PUMP_TEST`.
- Estado de buffer de ventas por surtidor: `REQ_PAYMENT_GET_BUFFER_STATUS` (alimenta la alarma de "ventas sin cobrar").
- Tanques por Router: eventos de lectura automática de sonda (producto, agua, temperatura) y entregas. La TG por IP sigue siendo la fuente directa; el Fusion sirve de respaldo.

### 18.5 Conexión y resiliencia
- Conectar, loguear, **pedir configuración** (surtidores, mangueras, productos, modos, tanques), suscribirse, pedir estado de todos (`000`) y ventas pendientes **antes** de aceptar órdenes de terminales.
- Heartbeat/ECHO con temporizadores propios; al perder, el estado pasa a "sin comunicación" y se bloquean nuevas autorizaciones. Reconexión con backoff y re-login (el FDC acepta un segundo login sin logoff previo).
- Todo dato sensible (tarjetas) se marca con `SENS` en el Router para que no quede en logs del Fusion.
- Seguridad: activar autenticación MD5 en FDC; red del Fusion aislada; el cifrado XOR del Router no se considera protección.

### 18.6 Simulador
El simulador del FCC implementa los dos protocolos (estados, `ReleaseToken`, bloqueo, buffers, ventas no controladas, cortes de red, mensajes duplicados o fuera de orden). Los ejemplos de las especificaciones sirven de pruebas de contrato.

## 19. Qué sigue faltando
- **Esquemas XSD de FDC de Wayne** (el IFSF define los mensajes, pero Wayne puede añadir campos) y qué versión de interfaz usa la estación.
- **Confirmar con Wayne:** puerto y modo FDC reales; si el Fusion permite POS + terminal de flota logueados a la vez y cómo reparte bloqueos; longitud del `ReleaseToken`; cómo se activa el módulo Payments del Router.
- **Manual de instalación del Fusion** (WU022752) y, si hay TG integrada, el de ATG (WU008823).
- **Registro por estación:** modelo del Fusion, versión de software, versión FDC, cantidad de caras y mangueras, módulo de pago electrónico.
- Los documentos 3.19 (POS–EPS) y 2-03 (REST) quedan como referencia para el cobro con terminal y una posible interfaz REST futura; no cambian el diseño actual.

## 20. Manual de instalación del servidor de aplicación Fusion (WU018258 Rev 03)
Es un manual de **hardware e instalación física**; no trae protocolo. Lo útil para el POS:
- **Red:** el Fusion se conecta por el puerto **LAN1** a un switch Ethernet. La IP de fábrica es 192.168.1.20 y se cambia en la instalación. La configuración web se abre desde cualquier equipo de la misma red con esa IP.
- **Implicación:** el Mac mini debe estar en la misma red que el Fusion, con IP fija del Fusion reservada y, si es posible, una red aislada para forecourt (con el POS como único equipo que lo alcanza).
- **Credenciales de fábrica:** el manual indica un usuario ADMIN con contraseña por defecto en equipos nuevos. Debe cambiarse en la instalación de cada estación y no guardarse en el repositorio.
- **Conexión de surtidores:** mediante tarjetas FIB (corriente de lazo, RS-485, LON, Nuovo Pignone/Logitron, PEC), hasta 2 en el servidor y hasta 6 más en una caja de E/S. Esto es físico y no afecta al POS, pero el **modelo de FIB y protocolo del surtidor** va en el registro por estación.
- **Licencia:** las funciones (por ejemplo módulos de pago, flota, Router) dependen de la licencia, ligada a la dirección MAC. Antes de diseñar una estación hay que confirmar qué módulos tiene licenciados.
- **Caja de seguridad de datos (DSB):** obligatoria en EE. UU./Canadá si los cables de datos comparten ducto con potencia; es informativa para RD.
- No cubre puertos de FDC ni Router: eso sigue pendiente del manual de programación y de Wayne.

## 21. Resultados del laboratorio (Fusion 5.9.9, 2 dic 2026)
Prueba real con la sonda contra un Fusion de laboratorio (Windows 10, FDC 2.2.2, hardware V2).

### 21.1 Puertos y protocolos confirmados
| Puerto | Estado | Uso |
|---|---|---|
| 3011 | abierto | Message Router (formato con barras; longitud = bytes desde la versión hasta `^`, sin contar `5|`) |
| 4710 | abierto tras habilitar el módulo | IFSF FDC (XML), sin autenticación (`alg=0`) |
| 80 | abierto | Configuración web |
El FDC no escuchaba hasta que se habilitó y reinició el módulo IFSF FDC.

### 21.2 Reglas del FDC de Wayne descubiertas
- **LogOn:** requiere `<InterfaceVersion>1.0</InterfaceVersion>` en `POSdata`; sin él responde `ValidationError`.
- **Vida del POS:** el mensaje correcto es `FDCMessage MessageType="POS_Ready"` (con guion bajo), con `MessageID` incremental, cada 10 s. `POSReady` (nombre del estándar) es rechazado con `MissingMandatoryData` y el Fusion cierra la sesión.
- **Vida del Fusion:** llega `FDC_Ready` (con guion bajo) cada 10 s.
- **Validación estricta:** el Fusion valida cada XML contra su esquema y responde `ValidationError` si falta un campo.
- **GetTotals:** necesita `<DeviceClass Type="FP" DeviceID="*" NozzleNo="*"/>`; devuelve por manguera `Amount`, `Volume`, `ProductNo1`.
- **Sin logueo:** cualquier petición responde `NoLogon`.
- **GetTLGConfiguration:** `WrongConfiguration` si no hay tanques configurados.
- **Sesión:** `ApplicationSender` y `WorkstationID` se devuelven tal cual; sirven para identificar al POS.

### 21.3 Configuración del laboratorio
- 4 surtidores (DeviceID 1–4), 3 mangueras cada uno (productos 3, 6 y 8). Productos definidos: 3, 6, 7, 8, 9 (el 7 y el 9 no están asignados a mangueras).
- Un modo de combustible (`ModeNo=1`). Modo de servicio actual: Full Service (debe pasar a autoservicio para que el POS controle).
- Moneda USD, galones; precios de relleno 999.9; sin tanques.
- Estado de surtidores: `FDC_ERRORSTATE` tras abrirlos, porque no hay surtidor ni simulador en el lazo `Local_1_1_loop` (protocolo Gilbarco).
- Módulos habilitados: AlarmTransferAgent, BIR Port, Database Mant, FileExchange, Flow Control, IFSF FDC, PADSS, ServiceModes, Shifts; módulo de pagos disponible por el Router (`REQ_PAYMENT_GET_BUFFER_STATUS`).

### 21.4 Impacto en el diseño
- El conector FDC arranca así: conectar → LogOn → VersionInfo → GetCountrySettings → GetProductTable → GetModeTable → GetDSPConfiguration → GetTLGConfiguration → GetFPState → GetAvailableFuelSaleTrxs → GetTotals → latido `POS_Ready` cada 10 s.
- Cada solicitud usa el esquema de IFSF y se valida con ejemplos reales; los nombres de Wayne se tratan como datos de configuración (tabla de nombres de mensaje), no como constantes del código.
- El simulador de FCC debe imitar estas diferencias (nombres `FDC_Ready` y `POS_Ready`, `ValidationError`, `NoLogon`, cierre de sesión a los 30 s sin latido).

### 21.5 Pendiente en laboratorio
- Surtidor o simulador en el lazo para salir de `FDC_ERRORSTATE`.
- Probar: abrir surtidor por FDC, autorizar con `ReleaseToken`, `FuelSaleTrx`, bloquear y limpiar venta.
- Cambiar a autoservicio, moneda y decimales; cargar precios reales.
