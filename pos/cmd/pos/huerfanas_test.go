package main

import (
	"strconv"
	"testing"
)

func itoa(n int) string { return strconv.Itoa(n) }

func TestHuerfanaBloqueaElCierreHastaQueSeResuelva(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	_, as := e.usuario(g, "Ana", "ASISTENTE", "9753", e.caja)
	e.abrirTurno(e.pista, tokA, 1, 2)
	e.ventaCobrada("v1", idA, 1, "efectivo", 100)
	e.alm.Huerfana(2, 77, "ajeno", 40, 8, "Payable") // despacho sin venta en la cara de Pedro
	e.alm.Huerfana(9, 78, "otro", 10, 2, "Payable")  // en una cara que no es suya: no lo bloquea

	cierre := map[string]any{"efectivo_contado": 100}
	if c, _, _ := e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, cierre); c != 409 {
		t.Fatalf("con huérfana en su cara no cierra: %d", c)
	}
	// el operario no las ve ni las resuelve
	if c, _, _ := e.llamar("GET", "/v1/huerfanas", e.pista, tokA, nil); c != 403 {
		t.Errorf("operario lista huérfanas: %d", c)
	}
	c, m, _ := e.llamar("GET", "/v1/huerfanas?estado=pendiente", e.caja, as, nil)
	hs, _ := m["huerfanas"].([]any)
	if c != 200 || len(hs) != 2 {
		t.Fatalf("lista de pendientes: %d %v", c, m)
	}
	var id float64
	for _, x := range hs {
		if h := x.(map[string]any); h["cara"] == 2.0 {
			id = h["id"].(float64)
		}
	}
	ruta := "/v1/huerfanas/" + itoa(int(id)) + "/resolucion"
	if c, _, _ := e.llamar("POST", ruta, e.pista, tokA, map[string]any{"motivo": "otro", "nota": "listo"}); c != 403 {
		t.Errorf("operario resolviendo: %d", c)
	}
	if c, _, _ := e.llamar("POST", ruta, e.caja, as, map[string]any{"motivo": "inventado", "nota": "algo"}); c != 400 {
		t.Errorf("motivo inválido: %d", c)
	}
	if c, _, _ := e.llamar("POST", ruta, e.caja, as, map[string]any{"motivo": "calibracion", "nota": " "}); c != 400 {
		t.Errorf("nota vacía: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/huerfanas/9999/resolucion", e.caja, as, map[string]any{"motivo": "otro", "nota": "algo"}); c != 404 {
		t.Errorf("huérfana inexistente: %d", c)
	}
	if c, _, _ := e.llamar("POST", ruta, e.caja, as, map[string]any{"motivo": "calibracion", "nota": "prueba del técnico"}); c != 204 {
		t.Fatalf("resolver: %d", c)
	}
	if c, _, _ := e.llamar("POST", ruta, e.caja, as, map[string]any{"motivo": "otro", "nota": "otra vez"}); c != 409 {
		t.Errorf("resolver dos veces: %d", c)
	}
	// queda constancia de quién y por qué
	_, m, _ = e.llamar("GET", "/v1/huerfanas?estado=resuelta", e.caja, as, nil)
	rs, _ := m["huerfanas"].([]any)
	if len(rs) != 1 || rs[0].(map[string]any)["motivo"] != "calibracion" || rs[0].(map[string]any)["resuelta_por"] == "" {
		t.Errorf("resueltas: %v", m)
	}
	if c, m, _ := e.llamar("POST", "/v1/turnos/actual/cierre", e.pista, tokA, cierre); c != 200 {
		t.Errorf("resuelta, ya cierra: %d %v", c, m)
	}
}
