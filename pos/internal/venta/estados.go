// Package venta define los estados de una venta y las transiciones permitidas.
package venta

import "fmt"

type Estado string

const (
	Creada      Estado = "CREADA"
	Autorizando Estado = "AUTORIZANDO"
	Autorizada  Estado = "AUTORIZADA"
	Abierta     Estado = "ABIERTA" // manguera levantada
	Despachando Estado = "DESPACHANDO"
	Colgada     Estado = "COLGADA" // venta terminada, lista para cobrar
	Cobrando    Estado = "COBRANDO"
	Cerrada     Estado = "CERRADA"
	Cancelando  Estado = "CANCELANDO" // se pidió cancelar; la cara sigue retenida hasta confirmar que el surtidor no despachó
	Cancelada   Estado = "CANCELADA"
	Fallida     Estado = "FALLIDA" // el Fusion rechazó la autorización
)

var permitidas = map[Estado][]Estado{
	Creada:      {Autorizando, Cancelada},
	Autorizando: {Autorizada, Abierta, Despachando, Fallida, Colgada},
	Autorizada:  {Abierta, Despachando, Colgada, Cancelada, Cancelando},
	// si el cliente despacha igual, la venta sigue su curso normal: nunca se pierde combustible entregado
	Cancelando:  {Cancelada, Abierta, Despachando, Colgada},
	Abierta:     {Despachando, Colgada},
	Despachando: {Colgada},
	Colgada:     {Cobrando, Cerrada},
	Cobrando:    {Cerrada, Colgada},
}

// Activa indica si la venta ocupa la cara (reserva atómica de cara).
func (e Estado) OcupaCara() bool {
	switch e {
	case Creada, Autorizando, Autorizada, Cancelando, Abierta, Despachando:
		return true
	}
	return false
}

func Permitida(de, a Estado) bool {
	for _, x := range permitidas[de] {
		if x == a {
			return true
		}
	}
	return false
}

type ErrTransicion struct{ De, A Estado }

func (e ErrTransicion) Error() string {
	return fmt.Sprintf("transición no permitida %s -> %s", e.De, e.A)
}
