package main

import (
	"io"
	"net/http"
	"strings"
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

func (e *entorno) abrirTurno(clave, tok string, caras ...int) {
	e.t.Helper()
	if c, m, _ := e.llamar("POST", "/v1/turnos", clave, tok, map[string]any{"caras": caras}); c != 201 {
		e.t.Fatalf("abrir turno %v: %d %v", caras, c, m)
	}
}

func TestCierreDeTurnoCuadraEfectivo(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	idB, tokB := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)

	if c, _, _ := e.llamar("GET", "/v1/turnos/actual", e.pista, tokA, nil); c != 404 {
		t.Errorf("sin abrir no hay turno: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": 0}); c != 404 {
		t.Errorf("cerrar sin turno: %d", c)
	}
	e.abrirTurno(e.pista, tokA, 1, 2, 3, 5)
	e.abrirTurno(e.pista2, tokB, 4)
	e.ventaCobrada("v1", idA, 1, "efectivo", 500)
	e.ventaCobrada("v2", idA, 2, "tarjeta", 300)
	e.ventaCobrada("v3", idA, 3, "efectivo", 250.50)
	e.ventaCobrada("w1", idB, 4, "efectivo", 999) // de otro operador: no cuenta
	e.ventaAutorizada("v4", idA, 5)               // sin terminar: bloquea el cierre

	c, m, _ := e.llamar("GET", "/v1/turnos/actual", e.pista, tokA, nil)
	if pc, _ := m["por_cara"].(map[string]any); pc["1"] != 500.0 || pc["2"] != 300.0 || pc["3"] != 250.5 {
		t.Errorf("por_cara: %v", m["por_cara"])
	}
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
	// un turno nuevo no arrastra las ventas anteriores
	e.abrirTurno(e.pista, tokA, 1)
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
	e.abrirTurno(e.pista, tokA, 1)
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

func TestTurnoExigeSurtidoresAsignados(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	_, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	_, tokB := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)
	venta := func(clave, tok string, cara int) int {
		c, _, _ := e.llamar("POST", "/v1/ventas", clave, tok, map[string]any{"request_id": "r", "cara": cara, "producto": 3, "forma_pago": "efectivo", "monto": 100})
		return c
	}
	// la validación va antes de tocar el Fusion: sin turno o con cara ajena es 409, no 503
	if c := venta(e.pista, tokA, 1); c != 409 {
		t.Errorf("sin turno no vende: %d", c)
	}
	for _, malo := range [][]int{{}, {0}, {100}, {1, -2}} {
		if c, _, _ := e.llamar("POST", "/v1/turnos", e.pista, tokA, map[string]any{"caras": malo}); c != 400 {
			t.Errorf("caras %v: %d", malo, c)
		}
	}
	e.abrirTurno(e.pista, tokA, 2, 1, 2) // duplicadas y desordenadas
	_, m, _ := e.llamar("GET", "/v1/turnos/actual", e.pista, tokA, nil)
	if cs, _ := m["caras"].([]any); len(cs) != 2 || cs[0] != 1.0 || cs[1] != 2.0 {
		t.Errorf("caras normalizadas: %v", m["caras"])
	}
	if c, _, _ := e.llamar("POST", "/v1/turnos", e.pista, tokA, map[string]any{"caras": []int{3}}); c != 409 {
		t.Errorf("segundo turno abierto: %d", c)
	}
	if c := venta(e.pista, tokA, 3); c != 409 {
		t.Errorf("cara no asignada: %d", c)
	}
	if c := venta(e.pista, tokA, 1); c != 503 { // asignada: llega al Fusion, que está caído en la prueba
		t.Errorf("cara asignada: %d", c)
	}
	// otro operador no puede tomar una cara ya asignada
	if c, _, _ := e.llamar("POST", "/v1/turnos", e.pista2, tokB, map[string]any{"caras": []int{2, 3}}); c != 409 {
		t.Errorf("cara de otro turno: %d", c)
	}
	e.abrirTurno(e.pista2, tokB, 3)
	// Pedro suelta la 2 y Luis la toma
	if c, m, _ := e.llamar("PUT", "/v1/turnos/actual/caras", e.pista, tokA, map[string]any{"caras": []int{1}}); c != 200 || len(m["caras"].([]any)) != 1 {
		t.Fatalf("soltar cara: %d %v", c, m)
	}
	if c, _, _ := e.llamar("PUT", "/v1/turnos/actual/caras", e.pista2, tokB, map[string]any{"caras": []int{2, 3}}); c != 200 {
		t.Errorf("tomar la cara suelta: %d", c)
	}
	if c := venta(e.pista, tokA, 2); c != 409 {
		t.Errorf("Pedro ya no tiene la 2: %d", c)
	}
}

func TestNoSeQuitaCaraConVentaSinTerminar(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	e.abrirTurno(e.pista, tokA, 1, 2)
	e.ventaAutorizada("v1", idA, 2)
	if c, _, _ := e.llamar("PUT", "/v1/turnos/actual/caras", e.pista, tokA, map[string]any{"caras": []int{1}}); c != 409 {
		t.Errorf("quitar cara con venta activa: %d", c)
	}
	e.alm.Transicion("v1", venta.Cancelando, "", nil)
	e.alm.Transicion("v1", venta.Cancelada, "", nil)
	if c, _, _ := e.llamar("PUT", "/v1/turnos/actual/caras", e.pista, tokA, map[string]any{"caras": []int{1}}); c != 200 {
		t.Errorf("quitar cara sin ventas pendientes: %d", c)
	}
}

func TestSupervisorAsignaSurtidores(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	_, as := e.usuario(g, "Ana", "ASISTENTE", "9753", e.caja)

	// un operario no abre turnos ajenos
	if c, _, _ := e.llamar("POST", "/v1/turnos", e.pista, tokA, map[string]any{"caras": []int{1}, "operador": "otro"}); c != 403 {
		t.Errorf("operario asignando a otro: %d", c)
	}
	// operador inexistente
	if c, _, _ := e.llamar("POST", "/v1/turnos", e.caja, as, map[string]any{"caras": []int{1}, "operador": "fantasma"}); c != 404 {
		t.Errorf("operador inexistente: %d", c)
	}
	// la asistente abre el turno de Pedro con las caras 1 y 2
	c, m, _ := e.llamar("POST", "/v1/turnos", e.caja, as, map[string]any{"caras": []int{1, 2}, "operador": idA})
	if c != 201 || m["operador"] != idA {
		t.Fatalf("asistente abre turno de Pedro: %d %v", c, m)
	}
	id := m["id"].(string)
	// Pedro ya lo ve como suyo y vende en esas caras (llega al Fusion, caído en la prueba: 503)
	if c, _, _ := e.llamar("GET", "/v1/turnos/actual", e.pista, tokA, nil); c != 200 {
		t.Errorf("Pedro ve su turno: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/ventas", e.pista, tokA, map[string]any{"request_id": "r", "cara": 2, "producto": 3, "forma_pago": "efectivo", "monto": 100}); c != 503 {
		t.Errorf("Pedro vende en la 2: %d", c)
	}
	// la asistente le cambia las caras; el operario no puede hacerlo por esa ruta
	if c, _, _ := e.llamar("PUT", "/v1/turnos/"+id+"/caras", e.pista, tokA, map[string]any{"caras": []int{3}}); c != 403 {
		t.Errorf("operario cambiando caras por id: %d", c)
	}
	c, m, _ = e.llamar("PUT", "/v1/turnos/"+id+"/caras", e.caja, as, map[string]any{"caras": []int{1, 3}})
	if cs, _ := m["caras"].([]any); c != 200 || len(cs) != 2 || cs[1] != 3.0 {
		t.Errorf("asistente cambia caras: %d %v", c, m)
	}
	if c, _, _ := e.llamar("PUT", "/v1/turnos/inexistente/caras", e.caja, as, map[string]any{"caras": []int{1}}); c != 404 {
		t.Errorf("turno inexistente: %d", c)
	}
	// turno cerrado: no se toca
	e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": 0})
	if c, _, _ := e.llamar("PUT", "/v1/turnos/"+id+"/caras", e.caja, as, map[string]any{"caras": []int{1}}); c != 409 {
		t.Errorf("turno cerrado: %d", c)
	}
}

func TestReporteDeTurnoPorAPI(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	_, tokB := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)
	_, as := e.usuario(g, "Ana", "ASISTENTE", "9753", e.caja)
	e.abrirTurno(e.pista, tokA, 1)
	e.ventaCobrada("v1", idA, 1, "efectivo", 500)

	texto := func(clave, tok, ruta string) (int, string) {
		req, _ := http.NewRequest("GET", e.srv.URL+ruta, nil)
		req.Header.Set("X-Terminal-Key", clave)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	c, txt := texto(e.pista, tokA, "/v1/turnos/actual/reporte")
	if c != 200 || !strings.Contains(txt, "PARCIAL") || !strings.Contains(txt, "Pedro") || !strings.Contains(txt, "500.00") {
		t.Fatalf("parcial propio: %d\n%s", c, txt)
	}
	_, m, _ := e.llamar("GET", "/v1/turnos/actual", e.pista, tokA, nil)
	id := m["id"].(string)
	e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, map[string]any{"efectivo_contado": 500})
	if c, txt := texto(e.pista, tokA, "/v1/turnos/"+id+"/reporte"); c != 200 || !strings.Contains(txt, "CUADRADO") {
		t.Errorf("cerrado propio: %d\n%s", c, txt)
	}
	if c, _ := texto(e.caja, as, "/v1/turnos/"+id+"/reporte"); c != 200 {
		t.Errorf("la asistente lo ve: %d", c)
	}
	if c, _ := texto(e.pista2, tokB, "/v1/turnos/"+id+"/reporte"); c != 404 {
		t.Errorf("otro operario no lo ve: %d", c)
	}
	if c, _ := texto(e.pista, tokA, "/v1/turnos/actual/reporte"); c != 404 {
		t.Errorf("sin turno abierto: %d", c)
	}
}
