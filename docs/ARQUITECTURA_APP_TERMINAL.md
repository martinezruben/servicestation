# Arquitectura de la app de terminal de pista (Android)

> Documento 2 de 2. El primero es `ARQUITECTURA_POS.md`.
> Lo marcado con **[CONFIRMAR]** depende del hardware elegido o de terceros.

## 1. Rol y principio rector

La app es una **extensión del POS**: un cliente delgado para una sola operación, vender combustible en pista. **No decide nada y no habla con el FCC, la TG ni el host.** Todo pasa por el POS de la estación.

- La app **pide**; el POS **decide**.
- La app **muestra** lo que el POS le informa; no calcula montos finales ni estados por su cuenta.
- Si hay duda sobre el estado de una venta, la app **pregunta al POS**.

```
 App (Android)                              POS de estación
┌───────────────────────────┐   REST + WebSocket (TLS)   ┌──────────────────┐
│ Interfaz (Compose)        │◄──────────────────────────►│ API de terminales│
│ Máquina de pantallas      │                            └──────────────────┘
│ Cliente POS (red)         │
│ Almacén local (cifrado)   │      USB/Bluetooth/interna
│ Servicio de impresión     │────────────────► impresora térmica
│ Lector de tarjetas (opc.) │────────────────► lector / PIN pad  [CONFIRMAR]
└───────────────────────────┘
```

## 2. Alcance (lo que SÍ y lo que NO)

**Sí:** PIN de operario · inicio con la última venta · nueva venta (surtidor, producto, pago, monto, confirmar) · seguimiento en vivo hasta la impresión · reimpresión, envío por correo y QR del PDF · consulta de precios.

**No:** estados de toda la pista, ventas de otros, reportes, turnos, cuadres, configuración, bloqueo de caras, tanques. Eso es del panel de estación.

## 3. Stack recomendado

- Kotlin con Jetpack Compose, arquitectura MVVM con un solo flujo de estado por pantalla.
- Ktor o OkHttp para REST y WebSocket. Serialización con kotlinx.serialization.
- Almacenamiento local cifrado (EncryptedSharedPreferences o base cifrada) solo para lo mínimo: identidad del dispositivo y la venta en curso.
- Impresión detrás de una **interfaz propia** (`ReceiptPrinter`) con un adaptador por equipo (sección 8). Terminales candidatos: Sunmi (serie V2) y H10.
- Modo quiosco (lock task) para que el operario no salga de la app.

## 3.1 Hardware candidato

| | Sunmi (V2 / V2 Pro / V2s) | H10 |
|---|---|---|
| Impresora | Integrada de 58 mm. Se maneja con el servicio de impresión de Sunmi | Integrada de 58 mm (a confirmar por modelo) |
| SDK de impresión | Librería `printerlibrary` de Sunmi o AIDL | **[CONFIRMAR]** el fabricante exacto y su SDK; si no hay, ESC/POS por el servicio del equipo |
| Android | Según modelo (11 en el V2s) | 13 o 14 según versión |
| Pantalla | 5.5 a 6 pulgadas | 5.5 pulgadas |

Notas:
- **"V10" no aparece como modelo de Sunmi.** Las series de mano de Sunmi son V1s, V2, V2 Pro, V2s y V3. Hay que confirmar el modelo exacto de la etiqueta o la caja antes de comprar o programar.
- **"H10"** parece ser un terminal genérico de otro fabricante, no de Sunmi. Su SDK de impresión y su servicio de soporte son distintos, así que no se puede asumir compatibilidad con el SDK de Sunmi.
- Ancho de papel de 58 mm en ambos: el diseño del ticket (32 caracteres por línea aprox., QR de tamaño moderado) debe pensarse para ese ancho.
- Probar en pista: sol directo, guantes, batería durante un turno completo y cobertura Wi-Fi en cada isla.

## 4. Identidad y acceso

1. **Alta del dispositivo (una vez, por un administrador):** el terminal se registra en el POS y recibe credenciales de dispositivo, guardadas en el almacén seguro de Android. Sin esto, la app no puede hablar con el POS.
2. **PIN de operario (cada turno o cada sesión):** 4 dígitos. La app lo envía al POS, que lo valida y responde con una sesión de corta vida. La app **nunca** guarda ni valida PINes por su cuenta.
3. Bloqueo por inactividad. Cerrar sesión descarta la sesión; el dispositivo sigue registrado.
4. Tras varios PIN incorrectos, el POS bloquea al operario en ese terminal por un tiempo.

## 5. Pantallas y flujo

```
 PIN ──► INICIO ──► NUEVA VENTA ──► EN CURSO ──► COBRO/IMPRESIÓN ──► LISTO ──► INICIO
          │  │
          │  └─► PRECIOS
          └────► REIMPRESIÓN (imprimir · correo · QR PDF)
```

**PIN:** teclado numérico y 4 puntos. Error claro si es incorrecto.

**Inicio:** botón grande de Nueva venta. Tarjeta con la última venta del operario en este terminal y acciones de reimpresión. Acceso a precios y cierre de sesión.

**Nueva venta (5 pasos, un dato por pantalla, botones grandes):**
1. Surtidor: cuadrícula de caras. Las que el POS informa como no disponibles aparecen apagadas.
2. Producto: con manguera y precio vigente.
3. Forma de pago: efectivo, tarjeta, crédito, flota. Flota pide tarjeta, placa y odómetro. Crédito pide cliente. Opción de comprobante con RNC (E31); por defecto, consumo (E32).
4. Monto: RD$ o galones, montos rápidos, lleno.
5. Confirmar: resumen y botón Preautorizar.

**En curso (la app solo refleja lo que el POS dice):**
- Autorizando → **Surtidor abierto: levanta la manguera** → Despachando (monto en vivo).
- Al colgar: venta finalizada → cobro (tarjeta: acercar o insertar; efectivo: recibir el monto real) → impresión.
- Listo: ticket y botón "Listo".

**Reimpresión:** tres opciones sobre la última venta: imprimir copia (marcada como reimpresión), enviar el PDF por correo (el POS lo envía) y QR de descarga del PDF (el enlace lo genera el POS, con vencimiento).

**Precios:** los que el POS tiene vigentes, con la hora de la última actualización.

## 6. Comunicación con el POS

- **REST** para comandos, siempre con un `request_id` único por intento. Si la respuesta no llega, la app reenvía el **mismo** `request_id` y el POS devuelve el resultado original. Nunca crea una segunda venta por reintento.
- **WebSocket** para eventos del POS: estado de la venta, avance de monto y volumen, estado de la cara, precios nuevos. Cada evento lleva un número de secuencia.
- **Reconexión:** reintento con backoff. Al reconectar, la app pide el estado actual de su venta en curso al POS (no confía en su memoria).
- La app guarda localmente solo el `id` de la venta en curso, para poder retomarla si se reinicia.

## 7. Comportamiento ante fallas

| Situación | Qué hace la app |
|---|---|
| Sin conexión al POS en el inicio | Muestra "Sin conexión" y no permite iniciar ventas. Reintenta sola. |
| Se pierde la conexión con una venta ya autorizada | Muestra "Reconectando…". El despacho **no se afecta**: el POS lo termina. Al volver, consulta y continúa. |
| La app se cierra o el equipo se reinicia en plena venta | Al abrir y pedir PIN, el POS le informa si hay una venta suya en curso y la app la retoma. |
| La autorización no llega | Tras un tiempo, consulta al POS el resultado; no asume ni reintenta a ciegas. |
| La cara se ocupa antes de confirmar | El POS rechaza la reserva y la app vuelve al paso 1 con mensaje claro. |
| La autorización expira (nadie levantó la manguera) | La app lo informa y vuelve al inicio. |
| El cobro falla | Se informa y se permite reintentar o cambiar a efectivo. |
| Se acaba el papel o falla la impresora | La app avisa, **no cierra la venta** y permite reintentar al reponer papel. El POS la deja como pendiente de impresión. |
| El operario toca "Cancelar" | Solo es posible antes de abrir el surtidor. Después, el POS decide. |
| Batería baja | Aviso visible. El POS recibe el nivel de batería de cada terminal para mostrarlo al supervisor. |

## 8. Impresión

- El **POS** emite el e-CF y envía a la app el contenido a imprimir (estructurado, con el código QR y el código de seguridad). La app lo formatea para papel de 58 mm.
- La app define una interfaz `ReceiptPrinter` (imprimir líneas, QR, código de barras, cortar, consultar estado: sin papel, tapa abierta, sobrecalentamiento). Cada equipo tiene un adaptador:
  - `SunmiPrinter`: usa el servicio de impresión integrado de Sunmi.
  - `H10Printer`: usa el SDK del fabricante del H10 **[CONFIRMAR]**.
  - `EscPosPrinter`: respaldo genérico por ESC/POS (por ejemplo, impresora Bluetooth externa).
- El adaptador se elige por el modelo del dispositivo al arrancar. El resto de la app no sabe qué equipo es.
- Antes de imprimir, la app consulta el estado de la impresora. Si no hay papel, avisa antes de empezar el cobro.
- Tras imprimir, la app **confirma** al POS. Si no hay confirmación, la venta queda como pendiente de impresión.
- Las copias llevan la marca "REIMPRESIÓN" y el POS cuenta cuántas se han hecho.
- La app no numera comprobantes. Solo el POS lo hace.

## 9. Pagos

- **Efectivo:** la app muestra el monto real a recibir. El operario confirma el cobro.
- **Tarjeta:** depende del lector. **[CONFIRMAR]** si el cobro lo hace un lector conectado al terminal, el POS con su procesador, o un PIN pad externo. La app nunca ve ni guarda el número de tarjeta, solo el resultado (aprobada, rechazada) y la referencia.
- **Crédito y flota:** el POS valida cliente, límites y productos permitidos. La app solo captura los datos y muestra la respuesta.

## 10. Seguridad

- Credenciales de dispositivo en el almacén seguro de Android (Keystore).
- TLS en toda la comunicación. Considerar fijar el certificado del POS.
- Sin datos sensibles en logs. Sin capturas de pantalla en la pantalla del PIN.
- Modo quiosco para impedir salir de la app. Lo gestiona un MDM si hay varios equipos **[CONFIRMAR]**.
- Actualizaciones de la app controladas por el MDM, fuera del horario de pista.
- Si el equipo se pierde, el administrador lo da de baja desde el POS y deja de funcionar al instante.

## 11. Rendimiento y estructura de código

- Una sola actividad, navegación por estado. Sin pantallas de carga largas: cada acción responde en menos de un segundo o muestra progreso.
- Botones de al menos 48 dp. Texto grande, alto contraste, uso con guantes y bajo el sol. Siempre color más icono, nunca solo color.
- Módulos: `ui`, `domain` (casos de uso), `data` (cliente POS, almacén), `printing`, `payments`.
- Estado de pantalla como un solo objeto inmutable que viene del POS; la UI no lo muta.

## 12. Pruebas

- Pruebas unitarias de los casos de uso y de los reintentos idempotentes.
- Pruebas con un **POS simulado** que reproduzca: caída de red a mitad de venta, eventos duplicados o fuera de orden, rechazo por cara ocupada, expiración, cobro fallido y falta de papel.
- Pruebas en el equipo real con la impresora real (formato, corte, caracteres con tilde).
- Piloto con un operario en una estación antes de desplegar.

## 13. Fases

1. Confirmar el modelo exacto, conseguir un equipo de prueba y validar impresión (texto, QR, tildes, corte) y estado de papel.
2. Alta de dispositivo, PIN y cliente del POS (con POS simulado).
3. Flujo de nueva venta y seguimiento en vivo.
4. Impresión, reimpresión, correo y QR.
5. Resiliencia: reconexión, retomar venta, modo quiosco.
6. Piloto y ajustes.

## 14. Pendientes por definir

- Confirmar el modelo exacto: Sunmi (V2, V2 Pro, V2s o V3) o H10, y el fabricante y SDK del H10.
- Si se usan los dos modelos a la vez en la misma estación (obliga a mantener los dos adaptadores de impresión).
- Cómo se cobra la tarjeta (lector propio, POS, PIN pad).
- MDM para gestionar los terminales.
- Tiempo de vida de la sesión del operario y de inactividad.
- Si el operario puede iniciar más de una venta a la vez (se recomienda una sola por terminal).

## 15. Tecnología recomendada

| Pieza | Elección | Motivo |
|---|---|---|
| Lenguaje | **Kotlin** | Es el lenguaje nativo de Android y da acceso limpio a la impresora, al lector y al modo quiosco. |
| Interfaz | **Jetpack Compose** | Estado declarativo, pantallas simples y rápidas. |
| Red | **Ktor** u **OkHttp** (REST y WebSocket) | Maduros, con reintentos y TLS configurable. |
| Serialización | **kotlinx.serialization** | Los modelos se generan desde el contrato OpenAPI del POS. |
| Almacén local | **EncryptedSharedPreferences** o una base cifrada pequeña | Solo identidad del dispositivo y el `id` de la venta en curso. No hay base de datos operativa en la app. |
| Impresión | Adaptadores detrás de `ReceiptPrinter` | Sunmi, H10 y ESC/POS (sección 8). |
| Gestión de flota | **MDM** | Modo quiosco, actualizaciones y baja remota (a confirmar). |

No se recomienda un framework multiplataforma (Flutter, React Native): la impresión integrada y el modo quiosco exigen código nativo, y solo hay Android en pista.

La app no tiene base de datos propia porque **la verdad vive en el POS**. Esto evita que la app y el POS discrepen tras una caída.

## 16. Cobro con terminal de pago y flota (cambios en la app)

Los pagos con tarjeta y flota los orquesta el POS (ver `ARQUITECTURA_POS.md`, secciones 15 y 16). La app solo muestra el estado y guía al operario.

Cobro con tarjeta (AZUL o CardNET):
- Al colgar la manguera, la pantalla de cobro muestra el monto real y el mensaje **"Pasa al terminal de pago"**, con el número o nombre del terminal.
- Estados que muestra: enviando monto al terminal, esperando al cliente, aprobada, rechazada, cancelada.
- Si el POS informa **cobro incierto**, la app muestra "Verificando el pago…" y **no ofrece reintentar** hasta que el POS responda. Esto evita cobrar dos veces.
- Si el cobro es rechazado, ofrece reintentar o cambiar a efectivo.

Flota con paso al FCC:
- Al elegir **Flota**, la app muestra que la cara queda **cedida al terminal de flota** y el tiempo restante de la delegación.
- Indica claramente: "Cara 08 abierta para el terminal de flota". El operario no puede preautorizar ni tocar esa cara.
- Mientras la delegación está activa, la app solo observa: espera, despachando y finalizada.
- Si la delegación expira o falla, la app lo informa y devuelve la cara. Si el despacho ocurrió pero la flota no confirmó, muestra "Pendiente de conciliación" y el operario avisa al supervisor.
- Se imprime el comprobante al terminar, con la marca de flota y el id de la venta del sistema.

Pantalla nueva: **"Pago en terminal"**, con un estado grande, el monto, el nombre del terminal y un botón de cancelar mientras el cliente no haya pagado.
