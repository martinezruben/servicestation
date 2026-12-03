# Catálogo de permisos del POS

Los permisos son códigos fijos definidos por el producto; el BOS los combina en roles (RBAC) y envía a cada estación los perfiles con su lista de permisos (el usuario solo tiene un perfil) (`docs/USUARIOS_BOS.md`). El POS ignora los códigos que no conoce.
**Versión del catálogo: 1** (el POS la informa en cada sync como `catalogo_permisos`).

| Código | Qué permite |
|---|---|
| `venta.crear` | Crear ventas, abrir su turno, cambiar sus surtidores |
| `venta.cobrar` | Cobrar ventas y cerrar su turno |
| `venta.ver_propias` | Ver sus propias ventas |
| `venta.ver_todas` | Ver las ventas de todos |
| `venta.anular` | Anular ventas (pendiente de implementar) |
| `venta.reimprimir` | Reimprimir comprobantes (pendiente de implementar) |
| `precios.cambiar` | Cambiar precios y órdenes de precio |
| `usuarios.ver` / `usuarios.administrar` / `usuarios.reset_pin` | Hoy solo en modo autónomo; en modo BOS los administra el BOS |
| `terminales.ver` / `terminales.administrar` / `terminales.desbloquear` | Terminales del POS |
| `turnos.asignar` | Abrir turno o cambiar surtidores a otro usuario |
| `huerfanas.resolver` | Ver y resolver transacciones huérfanas |
| `reportes.turno` | Ver turnos y reportes de todos |
| `reportes.todos` | Reportes completos |
| `config.editar` | Configuración |

Roles de fábrica del modo autónomo: **OPERARIO** (`venta.crear`, `venta.cobrar`, `venta.ver_propias`), **ASISTENTE** (operario + `venta.ver_todas`, `venta.anular`, `venta.reimprimir`, `usuarios.ver`, `usuarios.reset_pin`, `terminales.ver`, `terminales.desbloquear`, `reportes.turno`, `turnos.asignar`, `huerfanas.resolver`), **GERENTE** (asistente + `precios.cambiar`, `usuarios.administrar`, `terminales.administrar`, `reportes.todos`, `config.editar`).
