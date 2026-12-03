package servicio

import (
	"testing"

	"estacion/pos/internal/almacen"
)

func TestCarasDisponiblesYOcupadas(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, _ := nuevoServicio(t, addr)

	cs, err := s.Caras()
	if err != nil || len(cs) != 4 {
		t.Fatalf("caras=%v err=%v", cs, err)
	}
	for i, c := range cs {
		if c.Cara != i+1 || !c.Disponible || c.Ocupada || c.Estado != "FDC_READY" {
			t.Fatalf("cara %d: %+v", i+1, c)
		}
	}
	if _, err := s.CrearVenta(Pedido{RequestID: "r1", Cara: 2, Producto: 3, FormaPago: "efectivo", Monto: 100, Operador: "u"}); err != nil {
		t.Fatal(err)
	}
	cs, _ = s.Caras()
	if c := cs[1]; !c.Ocupada || c.Disponible {
		t.Fatalf("la cara 2 debía estar ocupada: %+v", c)
	}
	if c := cs[0]; c.Ocupada || !c.Disponible {
		t.Fatalf("la cara 1 sigue libre: %+v", c)
	}
}

func TestCarasSinFusion(t *testing.T) {
	s, _ := nuevoServicioSinFusion(t)
	if _, err := s.Caras(); err != ErrFCCDesconectado {
		t.Fatalf("esperaba ErrFCCDesconectado, got %v", err)
	}
}

func TestPreciosGuardaYAvisa(t *testing.T) {
	s, _ := nuevoServicioSinFusion(t)
	sub, _, _ := s.Eventos().Suscribir(0)
	defer sub.Cerrar()
	for _, c := range []struct {
		p      int
		n      string
		precio float64
	}{{0, "x", 1}, {3, "", 1}, {3, "Gasolina", 0}, {3, "Gasolina", -5}} {
		if err := s.FijarPrecio(c.p, c.n, c.precio, "u"); err != ErrPrecio {
			t.Errorf("%+v debía ser inválido, got %v", c, err)
		}
	}
	if err := s.FijarPrecio(3, "Gasolina Premium", 295.5, "u1"); err != nil {
		t.Fatal(err)
	}
	if err := s.FijarPrecio(3, "Gasolina Premium", 300, "u2"); err != nil { // actualiza, no duplica
		t.Fatal(err)
	}
	ps, _ := s.Precios()
	if len(ps) != 1 || ps[0].Precio != 300 || ps[0].Por != "u2" {
		t.Fatalf("%+v", ps)
	}
	e := <-sub.C
	if e.Tipo != "precios.actualizados" {
		t.Fatalf("%+v", e)
	}
	if l := e.Datos.([]almacen.Precio); l[0].Precio != 295.5 {
		t.Fatalf("el primer evento debía traer 295.5: %+v", l)
	}
}
