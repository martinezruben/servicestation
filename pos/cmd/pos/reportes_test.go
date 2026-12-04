package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"estacion/pos/internal/almacen"
)

func hoyRD() string { return time.Now().In(time.FixedZone("RD", -4*3600)).Format("2006-01-02") }

func TestReporteDeVentasAgrupaYSoloCuentaLoCobrado(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	e.ventaCobrada("v1", idA, 1, "efectivo", 500)
	e.ventaCobrada("v2", idA, 1, "tarjeta", 700)
	e.ventaCobrada("v3", idA, 2, "efectivo", 300)
	// una venta sin terminar y una cancelada NO cuentan
	if _, _, err := e.alm.Crear(&almacen.Venta{ID: "v4", RequestID: "r4", Cara: 3, Producto: 3, FormaPago: "efectivo", MontoPedido: 900, Token: "v4", Operador: idA, Terminal: "x"}); err != nil {
		t.Fatal(err)
	}

	// el operario no ve reportes
	if c, _, _ := e.llamar("GET", "/v1/reportes/ventas", e.pista, tokA, nil); c != 403 {
		t.Errorf("operario: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/reportes/ventas", e.panel, "", nil); c != 401 {
		t.Errorf("sin sesión: %d", c)
	}

	c, m, _ := e.llamar("GET", "/v1/reportes/ventas?agrupar=pago", e.panel, g, nil)
	if c != 200 {
		t.Fatalf("reporte: %d %v", c, m)
	}
	tot := m["total"].(map[string]any)
	if tot["ventas"].(float64) != 3 || tot["monto"].(float64) != 1500 {
		t.Fatalf("total debe ser 3 ventas y 1500 (sin la venta en curso): %v", tot)
	}
	filas := m["filas"].([]any)
	if len(filas) != 2 {
		t.Fatalf("2 formas de pago: %v", filas)
	}
	ef := filas[0].(map[string]any) // ordenadas por clave: efectivo, tarjeta
	if ef["clave"] != "efectivo" || ef["ventas"].(float64) != 2 || ef["monto"].(float64) != 800 {
		t.Errorf("efectivo: %v", ef)
	}

	_, m, _ = e.llamar("GET", "/v1/reportes/ventas?agrupar=cara", e.panel, g, nil)
	if f := m["filas"].([]any); len(f) != 2 || f[0].(map[string]any)["nombre"] != "Cara 01" || f[0].(map[string]any)["monto"].(float64) != 1200 {
		t.Errorf("por cara: %v", f)
	}
	_, m, _ = e.llamar("GET", "/v1/reportes/ventas?agrupar=operador", e.panel, g, nil)
	if f := m["filas"].([]any); len(f) != 1 || f[0].(map[string]any)["nombre"] != "Pedro" {
		t.Errorf("por operador debe traer el nombre, no el id: %v", f)
	}
	_, m, _ = e.llamar("GET", "/v1/reportes/ventas?agrupar=dia", e.panel, g, nil)
	if f := m["filas"].([]any); len(f) != 1 || f[0].(map[string]any)["clave"] != hoyRD() {
		t.Errorf("por día: %v (hoy RD %s)", f, hoyRD())
	}
}

func TestReporteDeVentasValidaYRespetaElRangoDeFechas(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, _ := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	e.ventaCobrada("v1", idA, 1, "efectivo", 500)

	for _, q := range []string{"desde=ayer", "desde=2026-12-05&hasta=2026-12-01", "agrupar=nada", "desde=2020-01-01&hasta=2026-12-01"} {
		if c, _, _ := e.llamar("GET", "/v1/reportes/ventas?"+q, e.panel, g, nil); c != 400 {
			t.Errorf("%s debía dar 400: %d", q, c)
		}
	}
	// un rango que no incluye hoy no suma la venta de hoy
	_, m, _ := e.llamar("GET", "/v1/reportes/ventas?desde=2020-01-01&hasta=2020-01-31", e.panel, g, nil)
	if m["total"].(map[string]any)["ventas"].(float64) != 0 || len(m["filas"].([]any)) != 0 {
		t.Errorf("rango viejo debe estar vacío: %v", m)
	}
	// ayer..mañana la incluye (cubre el borde del día en hora de la estación)
	ayer := time.Now().In(time.FixedZone("RD", -4*3600)).AddDate(0, 0, -1).Format("2006-01-02")
	man := time.Now().In(time.FixedZone("RD", -4*3600)).AddDate(0, 0, 1).Format("2006-01-02")
	_, m, _ = e.llamar("GET", "/v1/reportes/ventas?desde="+ayer+"&hasta="+man, e.panel, g, nil)
	if m["total"].(map[string]any)["ventas"].(float64) != 1 {
		t.Errorf("ayer..mañana debe incluir la venta de hoy: %v", m)
	}
}

func TestReporteDeVentasCSV(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, _ := e.usuario(g, "=Pedro", "OPERARIO", "2468", e.pista) // nombre con forma de fórmula
	e.ventaCobrada("v1", idA, 1, "efectivo", 500)

	req, _ := http.NewRequest("GET", e.srv.URL+"/v1/reportes/ventas?agrupar=operador&formato=csv", nil)
	req.Header.Set("X-Terminal-Key", e.panel)
	req.Header.Set("Authorization", "Bearer "+g)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	cuerpo, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("csv: %d %v", resp.StatusCode, resp.Header)
	}
	txt := string(cuerpo)
	if !strings.Contains(txt, "operador,ventas,galones,monto_rd") || !strings.Contains(txt, "500.00") || !strings.Contains(txt, "Total,1,") {
		t.Errorf("csv incompleto:\n%s", txt)
	}
	if strings.Contains(txt, "\n=Pedro") || !strings.Contains(txt, "'=Pedro") {
		t.Errorf("el nombre con = debe ir neutralizado:\n%s", txt)
	}
}
