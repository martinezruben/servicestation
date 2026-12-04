# Usuarios, perfiles y terminales del POS

> **Modo autónomo.** Con el BOS conectado los usuarios, roles, permisos y claves se definen en el BOS y bajan al POS: ver `docs/USUARIOS_BOS.md` (diseño por confirmar). Este documento describe el comportamiento actual, que se conserva sin BOS.

## Perfiles (hoy)
| | Operario | Asistente | Gerente |
|---|:-:|:-:|:-:|
| Crear venta y cobrar | sí | sí | sí |
| Ver sus propias ventas | sí | sí | sí |
| Ver ventas de todos | no | sí | sí |
| Anular venta *(pendiente de Wayne)* | no | sí | sí |
| Reimprimir / copia | no | sí | sí |
| Ver usuarios | no | sí (operarios y ella misma) | sí (todos) |
| Reiniciar PIN de otro | no | solo operarios | cualquiera |
| Crear / editar / desactivar usuarios | no | no | sí |
| Ver terminales y desbloquearlas | no | sí | sí |
| Registrar / desactivar terminales | no | no | sí |
| Abrir su turno (con sus surtidores) y cerrarlo | sí | sí | sí |
| Abrir turno o cambiar surtidores a otro usuario | no | sí (operarios y ella misma) | sí (todos) |
| Ver y resolver transacciones huérfanas | no | sí | sí |
| Reporte de turnos de todos | no | sí | sí |
| Reportes completos, precios, configuración | no | no | sí |

La tabla vive en `pos/internal/acceso/permisos.go`. Un perfil nuevo es una entrada ahí; no requiere migración.
Los permisos de anular, reimprimir, precios y reportes ya están definidos, pero esas funciones aún no existen en la API.

## Reglas
- **PIN de exactamente 4 dígitos**, único entre usuarios activos de la estación (el PIN identifica al operario; no hay usuario ni lista: se teclea y entra solo al 4.º dígito). Al crear, resetear o cambiar el PIN, si lo usa otro usuario activo se rechaza (409 `PIN_EN_USO`). Se rechazan repetidos (0000) y secuencias (1234, 4321).
- **Inicio con PIN solo**: el PIN identifica al usuario. Se guarda como HMAC con un secreto de la instalación, nunca en claro.
- **PIN temporal**: al crear un usuario o reiniciarle el PIN, entra con una sesión que solo puede cambiar el PIN (`PIN_TEMPORAL`).
- **Terminal registrada**: cada petición lleva `X-Terminal-Key`. La clave se muestra una sola vez y se guarda su hash.
  Un token robado no sirve desde otra terminal.
- **Una sesión por terminal**: un login nuevo cierra la anterior. Vence a los 30 min sin uso o a las 12 h.
- **Bloqueo por terminal**: 5 PIN errados seguidos bloquean la terminal 1, 2, 4, 8 y 15 min. Ni el PIN correcto entra mientras dure.
  Asistente o gerente la desbloquean desde otra terminal.
- Cambiar perfil, desactivar al usuario o desactivar la terminal **cierra las sesiones afectadas**.
- Nadie cambia su propio perfil ni se desactiva (evita quedarse sin gerente).
- Las ventas guardan el id del usuario y la terminal **de la sesión**, no de lo que diga el cuerpo de la petición.
  Una venta ajena responde 404 al operario.
- Auditoría: tabla `accesos` (login, fallos, bloqueos, altas, cambios de perfil, reinicios de PIN). Nunca guarda PIN.

## Instalación
```
pos admin primer-gerente -db pos.db -nombre "Ruben"      # imprime un PIN temporal, una sola vez
pos admin nueva-terminal -db pos.db -nombre "Panel" -tipo panel   # imprime la clave, una sola vez
```
Luego el gerente entra desde esa terminal, cambia su PIN y registra el resto desde la API.

## Límite conocido
Un PIN de 4 dígitos tiene 10 000 combinaciones. La defensa es el bloqueo por terminal y que la terminal esté registrada;
si alguien copia la base de datos, el PIN se descubre por fuerza bruta. Por eso la base y la red del POS deben quedar
dentro de la estación, y el gerente debería usar 6 dígitos.
