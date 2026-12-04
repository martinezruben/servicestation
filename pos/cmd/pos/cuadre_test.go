package main

import (
	"testing"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/venta"
)

// venta cobrada de un producto con volumen
func (e *entorno) ventaDeProducto(id, op string, cara, producto int, monto, volumen float64) {
	e.t.Helper()
	if _, _, err := e.alm.Crear(&almacen.Venta{ID: id, RequestID: "r" + id, Cara: cara, Producto: producto, FormaPago: "efectivo", MontoPedido: monto, Token: id, Operador: op, Terminal: "x"}); err != nil {
		e.t.Fatal(err)
	}
	for _, s := range []venta.Estado{venta.Autorizando, venta.Autorizada, venta.Abierta, venta.Despachando, venta.Colgada, venta.Cobrando} {
		if err := e.alm.Transicion(id, s, "", nil); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := e.alm.Transicion(id, venta.Cerrada, "", map[string]any{"monto": monto, "volumen": volumen}); err != nil {
		e.t.Fatal(err)
	}
}

func TestCuadreDelTurnoPorCombustibleYPorCara(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	_, tokB := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)
	e.alm.FijarPrecio(3, "Regular", 268.5, "t")
	e.alm.FijarPrecio(6, "Diesel", 233.9, "t")
	e.abrirTurno(e.pista, tokA, 1, 2)
	e.ventaDeProducto("a1", idA, 1, 3, 537, 2)
	e.ventaDeProducto("a2", idA, 1, 3, 268.5, 1)
	e.ventaDeProducto("a3", idA, 2, 6, 467.8, 2)

	c, m, _ := e.llamar("GET", "/v1/turnos/actual/cuadre", e.pista, tokA, nil)
	if c != 200 {
		t.Fatalf("cuadre: %d %v", c, m)
	}
	pc := m["por_combustible"].([]any)
	if len(pc) != 2 {
		t.Fatalf("2 combustibles: %v", pc)
	}
	reg, die := pc[0].(map[string]any), pc[1].(map[string]any)
	if reg["nombre"] != "Regular" || reg["ventas"] != 2.0 || reg["volumen"] != 3.0 || reg["monto"] != 805.5 {
		t.Errorf("regular: %v", reg)
	}
	if die["nombre"] != "Diesel" || die["volumen"] != 2.0 || die["monto"] != 467.8 {
		t.Errorf("diesel: %v", die)
	}
	tr := m["turno"].(map[string]any)["totalizadores"].([]any)
	if len(tr) != 2 || tr[0].(map[string]any)["vendido_volumen"] != 3.0 {
		t.Errorf("por cara: %v", tr)
	}

	// por id, el operador ve el suyo; otro operario no
	id := m["turno"].(map[string]any)["id"].(string)
	if c, _, _ := e.llamar("GET", "/v1/turnos/"+id+"/cuadre", e.pista, tokA, nil); c != 200 {
		t.Errorf("por id: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/turnos/"+id+"/cuadre", e.pista2, tokB, nil); c != 404 {
		t.Errorf("el turno de otro no se revela: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/turnos/"+id+"/cuadre", e.panel, g, nil); c != 200 {
		t.Errorf("el gerente ve cualquiera: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/turnos/inventado/cuadre", e.panel, g, nil); c != 404 {
		t.Errorf("inexistente: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/turnos/actual/cuadre", e.pista2, tokB, nil); c != 404 {
		t.Errorf("sin turno abierto: %d", c)
	}
}

func TestVentaTraeProductoYFecha(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	e.alm.FijarPrecio(6, "Diesel", 233.9, "t")
	e.abrirTurno(e.pista, tokA, 1)
	e.ventaDeProducto("p1", idA, 1, 6, 467.8, 2)
	c, m, _ := e.llamar("GET", "/v1/ventas/ultima", e.pista, tokA, nil)
	if c != 200 || m["producto"] != 6.0 || m["creada"] == "" || m["creada"] == nil {
		t.Fatalf("%d %v", c, m)
	}
	if _, ok := m["monto_pedido"]; !ok {
		t.Error("falta monto_pedido")
	}
}
