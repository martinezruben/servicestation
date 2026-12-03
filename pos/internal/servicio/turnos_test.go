package servicio

import (
	"os"
	"testing"

	"estacion/pos/internal/almacen"
)

// Con el simulador en el lazo: el cuadre por totalizador sale de las lecturas reales del Fusion.
func TestCuadreDeTurnoContraTotalizadoresDelFusion(t *testing.T) {
	if os.Getenv("CORTO") != "" {
		t.Skip()
	}
	addr := libre(t)
	arrancarSim(t, addr)
	s, _ := nuevoServicio(t, addr)

	tu, err := s.AbrirTurno("op1", "T1", []int{2})
	if err != nil {
		t.Fatal(err)
	}
	if x := tu.Totalizadores[0]; x.Inicial == nil || x.Estado != almacen.TramoAbierto {
		t.Fatalf("debe guardar la lectura inicial de la cara 2: %+v", x)
	}
	v, err := s.CrearVenta(Pedido{RequestID: "t1", Cara: 2, Producto: 6, FormaPago: "efectivo", Monto: 50, Operador: "op1", Terminal: "T1", ExigirTurno: true})
	if err != nil {
		t.Fatal(err)
	}
	esperar(t, s, v.ID, "COLGADA")
	if _, err := s.Cobrar(v.ID); err != nil {
		t.Fatal(err)
	}
	cerrado, err := s.CerrarTurno("op1", 50)
	if err != nil {
		t.Fatal(err)
	}
	x := cerrado.Totalizadores[0]
	if x.Estado != almacen.TramoOK || x.VendidoVolumen != 10 || x.DiferenciaVolumen == nil || *x.DiferenciaVolumen != 0 {
		t.Fatalf("el totalizador debe coincidir con lo vendido: %+v", x)
	}
	if cerrado.EfectivoEsperado != 50 || *cerrado.Diferencia != 0 {
		t.Errorf("efectivo: %+v", cerrado)
	}
}

func TestTurnoSinFusionQuedaSinLectura(t *testing.T) {
	s, _ := nuevoServicioSinFusion(t)
	if _, err := s.AbrirTurno("op1", "T1", []int{1}); err != nil {
		t.Fatal(err)
	}
	tu, err := s.CerrarTurno("op1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if x := tu.Totalizadores[0]; x.Estado != almacen.TramoSinLectura {
		t.Errorf("sin Fusion no hay cuadre por totalizador: %+v", x)
	}
}
