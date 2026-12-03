package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSyncEntregaOrdenesConCursorYAck(t *testing.T) {
	srv := httptest.NewServer(nuevo("k", "EST01", 30))
	defer srv.Close()
	post := func(path, clave, body string) (int, string) {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		if clave != "" {
			req.Header.Set("Authorization", "Bearer "+clave)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b := new(strings.Builder)
		buf := make([]byte, 4096)
		for {
			n, e := r.Body.Read(buf)
			b.Write(buf[:n])
			if e != nil {
				break
			}
		}
		return r.StatusCode, b.String()
	}
	if c, _ := post("/v1/sync", "mala", `{"estacion":"EST01"}`); c != 401 {
		t.Fatalf("clave mala: %d", c)
	}
	if c, _ := post("/v1/sync", "k", `{"estacion":"OTRA"}`); c != 403 {
		t.Fatalf("estación: %d", c)
	}
	post("/admin/ordenes", "", `{"items":[{"producto":3,"precio":1}]}`)
	_, r := post("/v1/sync", "k", `{"estacion":"EST01","cursor":""}`)
	if !strings.Contains(r, `"id":"h-1"`) || !strings.Contains(r, `"cursor":"1"`) {
		t.Fatalf("primera: %s", r)
	}
	_, r = post("/v1/sync", "k", `{"estacion":"EST01","cursor":"1","resultados":[{"orden_id":"h-1","estado":"APLICADA"}]}`)
	if strings.Contains(r, `"id":"h-1"`) || !strings.Contains(r, `"ack":[{"estado":"APLICADA","orden_id":"h-1"}]`) {
		t.Fatalf("segunda: %s", r)
	}
}

func TestSyncGuardaTurnosCerradosSinDuplicarYLosConfirma(t *testing.T) {
	srv := httptest.NewServer(nuevo("k", "EST01", 30))
	defer srv.Close()
	post := func(body string) string {
		req, _ := http.NewRequest("POST", srv.URL+"/v1/sync", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return string(b)
	}
	cuerpo := `{"estacion":"EST01","turnos_cerrados":[{"id":"t1","operador":"u1","estado":"CERRADO"},{"id":"t2","operador":"u2","estado":"CERRADO"}],"turnos_abiertos":[{"id":"t3","operador":"u3"}]}`
	r := post(cuerpo)
	if !strings.Contains(r, `"ack_turnos":["t1","t2"]`) {
		t.Fatalf("debe confirmar los dos turnos: %s", r)
	}
	post(cuerpo) // reenvío: no duplica
	resp, err := http.Get(srv.URL + "/admin/estado")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var est struct {
		TurnosCerrados []map[string]any `json:"turnos_cerrados"`
	}
	if err := json.Unmarshal(b, &est); err != nil || len(est.TurnosCerrados) != 2 {
		t.Errorf("turnos guardados: %d (esperaba 2): %s", len(est.TurnosCerrados), b)
	}
	if !strings.Contains(string(b), `"turnos_abiertos":[{"id":"t3"`) {
		t.Errorf("abiertos: %s", b)
	}
}

func TestSyncEntregaPerfilesYUsuariosPorCursorSoloEnModoBOS(t *testing.T) {
	srv := httptest.NewServer(nuevo("k", "EST01", 30))
	defer srv.Close()
	llamar := func(path, body string) map[string]any {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		return m
	}
	llamar("/admin/perfiles", `{"nombre":"Cajero","permisos":["venta.crear"],"version":1}`)
	llamar("/admin/usuarios", `{"id":"u-1","nombre":"Pedro","perfil":"Cajero","activo":true,"version":1,"pin":{"idx":"ab","version":1}}`)
	// sin catalogo_permisos (POS autónomo con host): no recibe directorio
	if m := llamar("/v1/sync", `{"estacion":"EST01"}`); m["perfiles"] != nil || m["usuarios"] != nil {
		t.Fatalf("sin modo BOS no hay directorio: %v", m)
	}
	m := llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1}`)
	if len(m["perfiles"].([]any)) != 1 || len(m["usuarios"].([]any)) != 1 || m["cursor_perfiles"] != "1" || m["cursor_usuarios"] != "1" {
		t.Fatalf("primer pedido: %v", m)
	}
	m = llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1,"cursor_perfiles":"1","cursor_usuarios":"1"}`)
	if len(m["perfiles"].([]any)) != 0 || len(m["usuarios"].([]any)) != 0 || m["cursor_usuarios"] != "1" {
		t.Fatalf("con cursor no repite: %v", m)
	}
}

func TestSimuladorAceptaCambioDePINSoloDesdeLaVersionVigente(t *testing.T) {
	srv := httptest.NewServer(nuevo("k", "EST01", 30))
	defer srv.Close()
	llamar := func(path, body string) map[string]any {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		return m
	}
	llamar("/admin/usuarios", `{"id":"u-1","nombre":"Pedro","perfil":"X","activo":true,"version":1,"pin":{"idx":"aa","version":1,"temporal":true}}`)
	ack := func(m map[string]any) map[string]any { return m["ack_pin"].([]any)[0].(map[string]any) }
	// parte de la versión vigente (1): aceptado, sube a 2 y el usuario se republica con el PIN nuevo
	m := llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1,"cambios_pin":[{"usuario_id":"u-1","pin_idx":"bb","base_version":1}]}`)
	a := ack(m)
	if a["aceptado"] != true || a["version"] != float64(2) || a["pin_idx"] != "bb" {
		t.Fatalf("ack: %v", a)
	}
	u := m["usuarios"].([]any)
	nuevo := u[len(u)-1].(map[string]any)
	if p := nuevo["pin"].(map[string]any); p["idx"] != "bb" || p["version"] != float64(2) || p["temporal"] != false {
		t.Fatalf("republicado: %v", nuevo)
	}
	// parte de una versión vieja (1 otra vez): conflicto, gana el BOS
	m = llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1,"cambios_pin":[{"usuario_id":"u-1","pin_idx":"cc","base_version":1}]}`)
	if a := ack(m); a["aceptado"] != false || a["version"] != float64(2) {
		t.Fatalf("conflicto: %v", a)
	}
	// usuario desconocido
	m = llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1,"cambios_pin":[{"usuario_id":"nadie","pin_idx":"cc","base_version":1}]}`)
	if a := ack(m); a["aceptado"] != false {
		t.Fatalf("desconocido: %v", a)
	}
}

func TestSyncEntregaTerminalesPorCursor(t *testing.T) {
	srv := httptest.NewServer(nuevo("k", "EST01", 30))
	defer srv.Close()
	llamar := func(path, body string) map[string]any {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		return m
	}
	llamar("/admin/terminales", `{"id":"t-1","nombre":"Pista A","tipo":"pista","activa":true,"clave_hash":"`+strings.Repeat("a", 64)+`","version":1}`)
	m := llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1}`)
	if len(m["terminales"].([]any)) != 1 || m["cursor_terminales"] != "1" {
		t.Fatalf("primer pedido: %v", m)
	}
	m = llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1,"cursor_terminales":"1"}`)
	if len(m["terminales"].([]any)) != 0 || m["cursor_terminales"] != "1" {
		t.Fatalf("con cursor no repite: %v", m)
	}
	if m := llamar("/v1/sync", `{"estacion":"EST01"}`); m["terminales"] != nil {
		t.Fatalf("sin modo BOS no hay terminales: %v", m)
	}
}

func TestSyncGuardaAuditoriaSinDuplicarYConfirmaElUltimo(t *testing.T) {
	srv := httptest.NewServer(nuevo("k", "EST01", 30))
	defer srv.Close()
	llamar := func(path, body string) map[string]any {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		return m
	}
	lote := `[{"id":1,"ts":"t","accion":"LOGIN"},{"id":2,"ts":"t","accion":"PIN_CAMBIADO"}]`
	m := llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1,"auditoria":`+lote+`}`)
	if m["ack_auditoria"] != float64(2) {
		t.Fatalf("ack: %v", m)
	}
	llamar("/v1/sync", `{"estacion":"EST01","catalogo_permisos":1,"auditoria":`+lote+`}`) // reenvío
	req, _ := http.NewRequest("GET", srv.URL+"/admin/estado", nil)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var est struct {
		Auditoria []any `json:"auditoria"`
	}
	json.NewDecoder(r.Body).Decode(&est)
	if len(est.Auditoria) != 2 {
		t.Fatalf("sin duplicar: %d", len(est.Auditoria))
	}
}
