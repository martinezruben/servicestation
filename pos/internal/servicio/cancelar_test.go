package servicio

import (
	"testing"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/fcc"
	"estacion/pos/internal/venta"
)

// venta puesta a mano en AUTORIZADA, sin que el Fusion tenga autorización (surtidor en reposo)
func ventaAutorizada(t *testing.T, alm *almacen.Almacen, id string, cara int) {
	t.Helper()
	if _, _, err := alm.Crear(&almacen.Venta{ID: id, RequestID: "r" + id, Cara: cara, Producto: 3, FormaPago: "efectivo", MontoPedido: 100, Token: id, Operador: "u", Terminal: "x"}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []venta.Estado{venta.Autorizando, venta.Autorizada} {
		if err := alm.Transicion(id, e, "", nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCancelarSinFusionRetieneLaCara(t *testing.T) {
	s, alm := nuevoServicioSinFusion(t)
	ventaAutorizada(t, alm, "v1", 1)
	v, err := s.Cancelar("v1")
	if err != nil || v.Estado != venta.Cancelando {
		t.Fatalf("debía quedar CANCELANDO: %+v %v", v, err)
	}
	// la cara sigue reservada: nadie más puede venderle
	if _, _, err := alm.Crear(&almacen.Venta{ID: "v2", RequestID: "r2", Cara: 1, Producto: 3, FormaPago: "efectivo", MontoPedido: 50, Token: "v2", Operador: "u", Terminal: "x"}); err != almacen.ErrCaraOcupada {
		t.Fatalf("la cara debía seguir ocupada: %v", err)
	}
	// idempotente
	if v, err := s.Cancelar("v1"); err != nil || v.Estado != venta.Cancelando {
		t.Fatalf("repetir: %+v %v", v, err)
	}
}

func TestCancelarSoloAntesDeDespachar(t *testing.T) {
	s, alm := nuevoServicioSinFusion(t)
	ventaAutorizada(t, alm, "v1", 1)
	alm.Transicion("v1", venta.Abierta, "", nil)
	if _, err := s.Cancelar("v1"); err != ErrEstado {
		t.Fatalf("con la manguera levantada no se cancela: %v", err)
	}
	if _, err := s.Cancelar("no-existe"); err != almacen.ErrNoExiste {
		t.Fatalf("%v", err)
	}
	// CREADA se cancela directo y libera la cara
	alm.Crear(&almacen.Venta{ID: "v3", RequestID: "r3", Cara: 3, Producto: 3, FormaPago: "efectivo", MontoPedido: 50, Token: "v3", Operador: "u", Terminal: "x"})
	if v, err := s.Cancelar("v3"); err != nil || v.Estado != venta.Cancelada {
		t.Fatalf("%+v %v", v, err)
	}
	if _, _, err := alm.Crear(&almacen.Venta{ID: "v4", RequestID: "r4", Cara: 3, Producto: 3, FormaPago: "efectivo", MontoPedido: 50, Token: "v4", Operador: "u", Terminal: "x"}); err != nil {
		t.Fatalf("la cara debía quedar libre: %v", err)
	}
}

// El Fusion no tiene la autorización y el surtidor está en reposo: la cancelación se confirma sola.
func TestCancelandoSeResuelveConSurtidorEnReposo(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, alm := nuevoServicio(t, addr)
	ventaAutorizada(t, alm, "v1", 1)
	v, err := s.Cancelar("v1") // al cancelar ya reconcilia: cara 1 en FDC_READY y sin transacción
	if err != nil || v.Estado != venta.Cancelada {
		t.Fatalf("debía quedar CANCELADA: %+v %v", v, err)
	}
}

// Si el cliente despacha igual mientras se cancelaba, la venta no se pierde: sigue y se cobra.
func TestCancelandoPeroElClienteDespacha(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, alm := nuevoServicio(t, addr)
	v, err := s.CrearVenta(Pedido{RequestID: "r1", Cara: 2, Producto: 3, FormaPago: "efectivo", Monto: 100, Operador: "u"})
	if err != nil || v.Estado != venta.Autorizada {
		t.Fatalf("%+v %v", v, err)
	}
	if c, err := s.Cancelar(v.ID); err != nil || c.Estado != venta.Cancelando {
		t.Fatalf("%+v %v", c, err) // el simulador abre a 1 s: aún estamos a tiempo
	}
	got := esperar(t, s, v.ID, venta.Colgada)
	if got.Monto != 100 {
		t.Fatalf("%+v", got)
	}
	if n := alm.Huerfanas(); n != 0 {
		t.Fatalf("no debía haber huérfanas: %d", n)
	}
	if c, err := s.Cobrar(v.ID); err != nil || c.Estado != venta.Cerrada {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestTransaccionDeVentaCanceladaVaAHuerfanas(t *testing.T) {
	s, alm := nuevoServicioSinFusion(t)
	alm.Crear(&almacen.Venta{ID: "v1", RequestID: "r1", Cara: 1, Producto: 3, FormaPago: "efectivo", MontoPedido: 50, Token: "v1", Operador: "u", Terminal: "x"})
	if err := alm.Transicion("v1", venta.Cancelada, "", nil); err != nil {
		t.Fatal(err)
	}
	s.ventaTerminada(nil, fccVenta("v1"))
	if n := alm.Huerfanas(); n != 1 {
		t.Fatalf("el combustible entregado debía quedar registrado: %d", n)
	}
	if v, _ := alm.Obtener("v1"); v.Estado != venta.Cancelada {
		t.Fatalf("la venta no se reabre sola: %s", v.Estado)
	}
}

func fccVenta(token string) fcc.VentaFCC {
	return fcc.VentaFCC{Dispositivo: 1, Seq: 7, Estado: "Payable", Token: token, Monto: 50, Volumen: 10}
}
