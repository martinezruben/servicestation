package venta

import "testing"

func TestTransiciones(t *testing.T) {
	ok := [][2]Estado{{Creada, Autorizando}, {Autorizando, Autorizada}, {Autorizada, Abierta}, {Abierta, Despachando}, {Despachando, Colgada}, {Colgada, Cobrando}, {Cobrando, Cerrada}}
	for _, p := range ok {
		if !Permitida(p[0], p[1]) {
			t.Errorf("debía permitir %s -> %s", p[0], p[1])
		}
	}
	no := [][2]Estado{{Cerrada, Colgada}, {Creada, Cerrada}, {Despachando, Cancelada}, {Fallida, Autorizada}}
	for _, p := range no {
		if Permitida(p[0], p[1]) {
			t.Errorf("no debía permitir %s -> %s", p[0], p[1])
		}
	}
	if !Despachando.OcupaCara() || Colgada.OcupaCara() {
		t.Error("ocupación de cara incorrecta")
	}
}
