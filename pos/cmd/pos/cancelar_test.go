package main

import (
	"testing"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/venta"
)

func (e *entorno) ventaAutorizada(id, op string, cara int) {
	e.t.Helper()
	if _, _, err := e.alm.Crear(&almacen.Venta{ID: id, RequestID: "r" + id, Cara: cara, Producto: 3, FormaPago: "efectivo", MontoPedido: 100, Token: id, Operador: op, Terminal: "x"}); err != nil {
		e.t.Fatal(err)
	}
	e.alm.Transicion(id, venta.Autorizando, "", nil)
	e.alm.Transicion(id, venta.Autorizada, "", nil)
}

func TestCancelarVentaPorAPI(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	_, tokB := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)
	e.ventaAutorizada("v1", idA, 1)
	e.ventaAutorizada("v2", idA, 2)

	if c, _, _ := e.llamar("DELETE", "/v1/ventas/v1", e.pista, "", nil); c != 401 {
		t.Errorf("sin sesión: %d", c)
	}
	if c, _, _ := e.llamar("DELETE", "/v1/ventas/v1", e.pista2, tokB, nil); c != 404 {
		t.Errorf("otro operario no puede cancelarla (404): %d", c)
	}
	c, m, _ := e.llamar("DELETE", "/v1/ventas/v1", e.pista, tokA, nil)
	if c != 200 || m["estado"] != "CANCELANDO" {
		t.Fatalf("el dueño cancela: %d %v", c, m)
	}
	if c, m, _ = e.llamar("DELETE", "/v1/ventas/v1", e.pista, tokA, nil); c != 200 || m["estado"] != "CANCELANDO" {
		t.Errorf("repetir es idempotente: %d %v", c, m)
	}
	// ya con la manguera levantada no se puede
	e.alm.Transicion("v2", venta.Abierta, "", nil)
	if c, _, _ := e.llamar("DELETE", "/v1/ventas/v2", e.pista, tokA, nil); c != 409 {
		t.Errorf("ABIERTA no se cancela: %d", c)
	}
	// la cara 1 sigue retenida mientras se cancela
	if _, _, err := e.alm.Crear(&almacen.Venta{ID: "v3", RequestID: "r3", Cara: 1, Producto: 3, FormaPago: "efectivo", MontoPedido: 50, Token: "v3", Operador: idA, Terminal: "x"}); err != almacen.ErrCaraOcupada {
		t.Errorf("la cara debía seguir ocupada: %v", err)
	}
	if c, _, _ := e.llamar("DELETE", "/v1/ventas/no-existe", e.pista, tokA, nil); c != 404 {
		t.Errorf("inexistente: %d", c)
	}
}
