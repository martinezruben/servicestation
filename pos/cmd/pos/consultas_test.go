package main

import (
	"testing"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/venta"
)

func TestPreciosPermisosYValidacion(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	_, tokOp := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)

	if c, _, _ := e.llamar("GET", "/v1/precios", e.pista, "", nil); c != 401 {
		t.Errorf("sin sesión: %d", c)
	}
	if c, _, _ := e.llamar("PUT", "/v1/precios/3", e.pista, tokOp, map[string]any{"nombre": "Gasolina", "precio": 290}); c != 403 {
		t.Errorf("el operario no cambia precios: %d", c)
	}
	for _, cuerpo := range []map[string]any{{"nombre": "", "precio": 290}, {"nombre": "G", "precio": 0}, {"nombre": "G", "precio": -1}} {
		if c, _, _ := e.llamar("PUT", "/v1/precios/3", e.panel, g, cuerpo); c != 400 {
			t.Errorf("%v debía dar 400: %d", cuerpo, c)
		}
	}
	if c, _, _ := e.llamar("PUT", "/v1/precios/abc", e.panel, g, map[string]any{"nombre": "G", "precio": 1}); c != 400 {
		t.Errorf("producto no numérico: %d", c)
	}
	// el cambio manual crea una orden inmediata local: 202, y la lista NO cambia hasta que el Fusion confirme
	c, m, _ := e.llamar("PUT", "/v1/precios/3", e.panel, g, map[string]any{"nombre": "Gasolina Premium", "precio": 295.5})
	if c != 202 || m["origen"] != "local" || m["estado"] != "RECIBIDA" {
		t.Fatalf("gerente pide cambio de precio: %d %v", c, m)
	}
	c, m, _ = e.llamar("GET", "/v1/precios", e.pista, tokOp, nil)
	if ps, _ := m["precios"].([]any); c != 200 || len(ps) != 0 {
		t.Fatalf("la lista no debía cambiar sin confirmación del Fusion: %d %v", c, m)
	}
}

func TestListadoYUltimaVenta(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	idB, tokB := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)
	_, tokAs := e.usuario(g, "Ana", "ASISTENTE", "1592", e.caja)

	if c, _, _ := e.llamar("GET", "/v1/ventas/ultima", e.pista, tokA, nil); c != 404 {
		t.Errorf("sin ventas: %d", c)
	}
	mk := func(id, op string, cara int) {
		if _, _, err := e.alm.Crear(&almacen.Venta{ID: id, RequestID: "r" + id, Cara: cara, Producto: 3, FormaPago: "efectivo", MontoPedido: 100, Token: "t" + id, Operador: op, Terminal: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	mk("v1", idA, 1)
	mk("v2", idB, 2)
	mk("v3", idA, 3)
	e.alm.Transicion("v3", venta.Cancelada, "", nil)

	_, m, _ := e.llamar("GET", "/v1/ventas/ultima", e.pista, tokA, nil)
	if m["id"] != "v3" {
		t.Errorf("última de Pedro: %v", m)
	}
	_, m, _ = e.llamar("GET", "/v1/ventas/ultima", e.pista2, tokB, nil)
	if m["id"] != "v2" {
		t.Errorf("última de Luis: %v", m)
	}
	ids := func(tok, clave, q string) (out []string) {
		_, m, _ := e.llamar("GET", "/v1/ventas"+q, clave, tok, nil)
		for _, x := range m["ventas"].([]any) {
			out = append(out, x.(map[string]any)["id"].(string))
		}
		return
	}
	if got := ids(tokA, e.pista, ""); len(got) != 2 || got[0] != "v3" || got[1] != "v1" {
		t.Errorf("Pedro ve solo las suyas, la más nueva primero: %v", got)
	}
	// un operario no puede mirar a otro con ?operador=
	if got := ids(tokA, e.pista, "?operador="+idB); len(got) != 2 || got[0] != "v3" {
		t.Errorf("el filtro operador no debe saltarse la visibilidad: %v", got)
	}
	if got := ids(tokAs, e.caja, ""); len(got) != 3 {
		t.Errorf("la asistente ve todas: %v", got)
	}
	if got := ids(tokAs, e.caja, "?operador="+idB); len(got) != 1 || got[0] != "v2" {
		t.Errorf("filtro por operador: %v", got)
	}
	if got := ids(tokAs, e.caja, "?estado=CANCELADA"); len(got) != 1 || got[0] != "v3" {
		t.Errorf("filtro por estado: %v", got)
	}
	if got := ids(tokAs, e.caja, "?cara=1&limite=1"); len(got) != 1 || got[0] != "v1" {
		t.Errorf("filtro por cara: %v", got)
	}
	if got := ids(tokAs, e.caja, "?limite=2"); len(got) != 2 {
		t.Errorf("límite: %v", got)
	}
}

func TestCarasSinFusionDa503(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	if c, _, _ := e.llamar("GET", "/v1/caras", e.panel, "", nil); c != 401 {
		t.Errorf("sin sesión: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/caras", e.panel, g, nil); c != 503 {
		t.Errorf("sin Fusion: %d", c)
	}
}

func TestLecturasDelPanelPermisosYSinFusion(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	_, tokOp := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	for _, ruta := range []string{"/v1/totales", "/v1/sync", "/v1/configuracion"} {
		if c, _, _ := e.llamar("GET", ruta, e.pista, "", nil); c != 401 {
			t.Errorf("%s sin sesión: %d", ruta, c)
		}
		if c, _, _ := e.llamar("GET", ruta, e.pista, tokOp, nil); c != 403 {
			t.Errorf("%s con operario: %d", ruta, c)
		}
	}
	if c, _, _ := e.llamar("GET", "/v1/totales", e.panel, g, nil); c != 503 {
		t.Errorf("totales sin Fusion debía dar 503: %d", c)
	}
	c, m, _ := e.llamar("GET", "/v1/sync", e.panel, g, nil)
	if c != 200 || m["activo"] != false {
		t.Errorf("sync autónomo: %d %v", c, m)
	}
	c, m, _ = e.llamar("GET", "/v1/configuracion", e.panel, g, nil)
	if c != 200 || m["fusion_conectado"] != false || m["modo_bos"] != false {
		t.Errorf("configuración: %d %v", c, m)
	}
}

func TestTanquesPermisosYSinConfigurar(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	_, tokOp := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	if c, _, _ := e.llamar("GET", "/v1/tanques", e.pista, tokOp, nil); c != 403 {
		t.Errorf("el operario no ve tanques: %d", c)
	}
	c, m, _ := e.llamar("GET", "/v1/tanques", e.panel, g, nil)
	if c != 200 || m["configurado"] != false || len(m["tanques"].([]any)) != 0 {
		t.Errorf("sin TG: %d %v", c, m)
	}
}
