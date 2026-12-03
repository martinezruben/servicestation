package servicio

import "testing"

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
