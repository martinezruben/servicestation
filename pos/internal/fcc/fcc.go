// Package fcc define la interfaz neutral entre el POS y el controlador de surtidores (Fusion).
// El servicio solo conoce esta interfaz; cada protocolo (IFSF FDC, Message Router) es un adaptador.
package fcc

import (
	"errors"
)

var (
	ErrSinConexion = errors.New("fdc: sin conexión")
	ErrTimeout     = errors.New("fdc: tiempo de espera agotado")
	// ErrNoImplementado: el adaptador aún no soporta la operación (formato sin verificar contra el Fusion).
	ErrNoImplementado = errors.New("fcc: operación no implementada en este protocolo")
)

// ErrFCC es un error de negocio devuelto por el Fusion.
type ErrFCC struct{ Codigo string }

func (e *ErrFCC) Error() string { return "fcc: " + e.Codigo }

// VentaFCC es una transacción de combustible informada por el Fusion.
type VentaFCC struct {
	Dispositivo  int
	Manguera     int
	Seq          int
	Estado       string // Payable | Locked | ...
	Token        string
	Monto        float64
	Volumen      float64
	Precio       float64
	Producto     int
	BloqueadaPor string
}

// EstadoSurtidor: estado normalizado al vocabulario FDC (FDC_STARTED, FDC_FUELLING, ...).
type EstadoSurtidor struct {
	Dispositivo  int
	Estado       string
	BloqueadoPor string
}

// Totalizador por manguera.
type Totalizador struct {
	Dispositivo, Manguera int
	Monto, Volumen        float64
}

// Evento no solicitado: exactamente uno de los dos campos viene lleno.
type Evento struct {
	Estado *EstadoSurtidor
	Venta  *VentaFCC
}

// Conector es lo que el servicio necesita del Fusion.
type Conector interface {
	Autorizar(dev int, monto float64, token string, bloquear bool, productos []int) error
	Bloquear(dev, seq int) error
	Limpiar(dev, seq int) error
	// CambiarPrecios fija el precio vigente por producto. NO garantiza todo o nada (FDC manda un producto por
	// petición): el POS siempre confirma leyendo Precios() después de cambiar y reintenta la orden completa.
	// Precios lee los vigentes. La forma de ChangeFuelPrice sigue sin verificar contra el Fusion real.
	CambiarPrecios(precios map[int]float64) error
	Precios() (map[int]float64, error)
	// Cancelar anula una autorización que nadie usó. ErrNoImplementado hasta que Wayne confirme el comando (pregunta 19).
	Cancelar(dev int) error
	Totales() ([]Totalizador, error)
	Detalles() ([]VentaFCC, error)
	Estados() (map[int]string, error)
	Notificar() <-chan Evento
	Cerrado() <-chan struct{}
	Cerrar()
}

// Conectar abre una conexión con el Fusion.
type Conectar func(addr, app, ws string) (Conector, error)
