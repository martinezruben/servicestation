package main

import (
	"testing"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/venta"
)

// cierra una venta de punta a punta con el monto y la forma de pago dados
func (e *entorno) ventaCobrada(id, op string, cara int, fp string, monto float64) {
	e.t.Helper()
	if _, _, err := e.alm.Crear(&almacen.Venta{ID: id, RequestID: "r" + id, Cara: cara, Producto: 3, FormaPago: fp, MontoPedido: monto, Token: id, Operador: op, Terminal: "x"}); err != nil {
		e.t.Fatal(err)
	}
	for _, s := range []venta.Estado{venta.Autorizando, venta.Autorizada, venta.Abierta, venta.Despachando, venta.Colgada, venta.Cobrando} {
		if err := e.alm.Transicion(id, s, "", nil); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := e.alm.Transicion(id, venta.Cerrada, "", map[string]any{"monto": monto}); err != nil {
		e.t.Fatal(err)
	}
}

func TestCierreDeTurnoCuadraEfectivo(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	idB, tokB := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)

	if c, _, _ := e.llamar("GET", "/v1/turnos/actual", e.pista, tokA, nil); c != 404 {
		t.Errorf("sin ventas no hay turno: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": 0}); c != 404 {
		t.Errorf("cerrar sin turno: %d", c)
	}
	e.ventaCobrada("v1", idA, 1, "efectivo", 500)
	e.ventaCobrada("v2", idA, 2, "tarjeta", 300)
	e.ventaCobrada("v3", idA, 3, "efectivo", 250.50)
	e.ventaCobrada("w1", idB, 4, "efectivo", 999) // de otro operador: no cuenta
	e.ventaAutorizada("v4", idA, 5)                // sin terminar: bloquea el cierre

	c, m, _ := e.llamar("GET", "/v1/turnos/actual", e.pista, tokA, nil)
	if c != 200 || m["efectivo_esperado"] != 750.5 || m["ventas"] != 3.0 || m["total"] != 1050.5 {
		t.Fatalf("turno en vivo: %d %v", c, m)
	}
	if c, _, _ := e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{}); c != 400 {
		t.Errorf("falta efectivo_contado: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": -1}); c != 400 {
		t.Errorf("negativo: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": 750.5}); c != 409 {
		t.Errorf("con una venta sin terminar no cierra: %d", c)
	}
	e.alm.Transicion("v4", venta.Cancelando, "", nil)
	e.alm.Transicion("v4", venta.Cancelada, "", nil)

	c, m, _ = e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": 740})
	if c != 200 || m["estado"] != "CERRADO" || m["efectivo_esperado"] != 750.5 || m["efectivo_contado"] != 740.0 || m["diferencia"] != -10.5 || m["canceladas"] != 1.0 {
		t.Fatalf("cierre: %d %v", c, m)
	}
	pp, _ := m["por_pago"].(map[string]any)
	if pp["efectivo"] != 750.5 || pp["tarjeta"] != 300.0 {
		t.Errorf("por_pago: %v", pp)
	}
	if c, _, _ := e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": 740}); c != 404 {
		t.Errorf("segundo cierre: no hay turno abierto: %d", c)
	}
	// el turno del otro operador sigue abierto y no cambió
	c, m, _ = e.llamar("GET", "/v1/turnos/actual", e.pista2, tokB, nil)
	if c != 200 || m["efectivo_esperado"] != 999.0 {
		t.Errorf("turno de Luis: %d %v", c, m)
	}
	// la próxima venta abre un turno nuevo, sin arrastrar las anteriores
	e.ventaCobrada("v5", idA, 1, "efectivo", 100)
	c, m, _ = e.llamar("GET", "/v1/turnos/actual", e.pista, tokA, nil)
	if c != 200 || m["efectivo_esperado"] != 100.0 || m["ventas"] != 1.0 {
		t.Errorf("turno nuevo: %d %v", c, m)
	}
}

func TestListaDeTurnosSoloSupervisores(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	e.ventaCobrada("v1", idA, 1, "efectivo", 500)
	e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": 500})

	if c, _, _ := e.llamar("GET", "/v1/turnos", e.pista, tokA, nil); c != 403 {
		t.Errorf("el operario no lista turnos: %d", c)
	}
	c, m, _ := e.llamar("GET", "/v1/turnos?operador="+idA, e.panel, g, nil)
	ts, _ := m["turnos"].([]any)
	if c != 200 || len(ts) != 1 {
		t.Fatalf("lista: %d %v", c, m)
	}
	if t0 := ts[0].(map[string]any); t0["estado"] != "CERRADO" || t0["diferencia"] != 0.0 {
		t.Errorf("turno cerrado congelado: %v", t0)
	}
}
