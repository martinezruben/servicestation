// Package acceso: usuarios, perfiles, terminales y sesiones del POS.
package acceso

// Perfil agrupa permisos. Para agregar uno nuevo basta una entrada en `permisos` y en `rango`.
type Perfil string

const (
	Gerente   Perfil = "GERENTE"
	Asistente Perfil = "ASISTENTE"
	Operario  Perfil = "OPERARIO"
)

type Permiso string

const (
	VentaCrear            Permiso = "venta.crear"
	VentaCobrar           Permiso = "venta.cobrar"
	VentaVerPropias       Permiso = "venta.ver_propias"
	VentaVerTodas         Permiso = "venta.ver_todas"
	VentaAnular           Permiso = "venta.anular"
	VentaReimprimir       Permiso = "venta.reimprimir"
	PreciosCambiar        Permiso = "precios.cambiar"
	UsuariosVer           Permiso = "usuarios.ver"
	UsuariosAdministrar   Permiso = "usuarios.administrar"
	UsuariosResetPIN      Permiso = "usuarios.reset_pin"
	TerminalesVer         Permiso = "terminales.ver"
	TerminalesAdministrar Permiso = "terminales.administrar"
	TerminalesDesbloquear Permiso = "terminales.desbloquear"
	TurnosAsignar         Permiso = "turnos.asignar"
	HuerfanasResolver     Permiso = "huerfanas.resolver"
	ReportesTurno         Permiso = "reportes.turno"
	ReportesTodos         Permiso = "reportes.todos"
	ConfigEditar          Permiso = "config.editar"
)

var operario = []Permiso{VentaCrear, VentaCobrar, VentaVerPropias}

var asistente = append(append([]Permiso{}, operario...),
	VentaVerTodas, VentaAnular, VentaReimprimir,
	UsuariosVer, UsuariosResetPIN,
	TerminalesVer, TerminalesDesbloquear,
	ReportesTurno, TurnosAsignar, HuerfanasResolver)

var gerente = append(append([]Permiso{}, asistente...),
	PreciosCambiar, UsuariosAdministrar, TerminalesAdministrar, ReportesTodos, ConfigEditar)

var permisos = map[Perfil][]Permiso{Operario: operario, Asistente: asistente, Gerente: gerente}

// rango define la jerarquía: nadie administra a un perfil igual o superior (salvo el gerente).
var rango = map[Perfil]int{Operario: 1, Asistente: 2, Gerente: 3}

func (p Perfil) Valido() bool { _, ok := permisos[p]; return ok }

// Permisos devuelve la lista de permisos del perfil.
func Permisos(p Perfil) []Permiso { return append([]Permiso(nil), permisos[p]...) }

// tiene: permiso de FÁBRICA del perfil (los perfiles guardados en la tabla `perfiles` pueden diferir).
func (p Perfil) tiene(x Permiso) bool {
	for _, q := range Permisos(p) {
		if q == x {
			return true
		}
	}
	return false
}
