# Preguntas para Wayne / Dover Fueling Solutions
Estación: ______  Fusion modelo: ______  Versión de software: ______

## Interfaz y protocolo
1. ¿Qué interfaz recomiendan para un POS de terceros: IFSF FDC (XML) o Message Router (puerto 3011)? ¿Pueden convivir?
2. ¿Qué puerto y qué versión de interfaz FDC (00.05, 00.07, 01.00) tiene esta estación? ¿Pueden entregar los esquemas XSD de Wayne?
3. ¿Es obligatoria la autenticación MD5 en FDC? ¿Cómo se configura la passphrase?
4. ¿Qué campos propios de Wayne agrega el FDC sobre el estándar IFSF?

## Autorización y ventas
5. ¿Longitud máxima y caracteres permitidos del `ReleaseToken`? ¿Se devuelve intacto en `FuelSaleTrx`?
6. ¿Cuántos clientes pueden estar logueados a la vez (POS y terminal de flota)? ¿Cómo reparte el Fusion los bloqueos y las autorizaciones entre ellos?
7. En modo autoservicio, ¿cuál es la configuración recomendada de buffers de ventas sin cobrar y de tiempos de autorización?
8. ¿Qué pasa con una autorización pendiente y con una venta bloqueada si el POS pierde la conexión? ¿En cuánto tiempo se liberan?
9. ¿Cómo se informan las ventas no controladas y las de prueba?

## Totalizadores, precios y tanques
10. ¿Cuál es la forma recomendada de obtener totalizadores iniciales y finales por venta con FDC?
11. ¿Cómo se cambia un precio con hora programada y cómo se confirma que el surtidor lo aplicó?
12. ¿Qué datos de tanques entrega el Fusion si hay una TG conectada, y con qué frecuencia?

## Pagos, flota y licencias
13. ¿Qué módulos tiene licenciados esta estación (Router, pagos, flota, turnos)? ¿Cómo se verifica?
14. Para tarjeta de flota: ¿el terminal de flota se conecta como otro cliente del Fusion? ¿Qué mensajes usa?
15. ¿El módulo Payments del Router es necesario para marcar ventas con atributos?

## Operación
16. ¿Hay un Fusion o simulador de pruebas disponible para desarrollo? ¿Con qué condiciones?
17. ¿Cómo se actualiza el Fusion y qué cambios de interfaz trae cada versión?
18. ¿Cuál es el canal de soporte técnico para integradores?

## Agregadas tras las pruebas de laboratorio
19. ¿Cómo se cancela una autorización que nadie usó (surtidor AUTHORISED sin manguera levantada)? ¿CloseDevice, TerminateFuelling u otro comando? ¿Existe un tiempo máximo configurable?
20. ¿El nombre de la solicitud de detalle de venta es `GetFuelSaleTrxDetails` o `GetFuelSalesTrxDetails`? ¿Qué devuelve cuando la venta fue bloqueada por otro cliente?
21. Al caerse el POS que bloqueó una venta, ¿cuánto tarda el Fusion en liberarla y a qué estado pasa (Payable o Cleared)?
22. El mensaje de vida del POS es `POS_Ready` y el del Fusion `FDC_Ready` (con guion bajo), distinto del estándar. ¿Hay documentación de las otras diferencias?
23. ¿Un cambio de precio programado (FDC o Router) se conserva si el Fusion se reinicia antes de la hora? ¿Cuántos cambios pendientes admite?
24. ¿Qué pasa con una venta en curso en un surtidor cuando entra el nuevo precio? ¿Hay un modo de aplicarlo solo con la cara en reposo?
25. ¿Cómo se lee el precio vigente por producto o manguera para confirmar que se aplicó (FDC y Router)?
