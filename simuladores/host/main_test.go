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
