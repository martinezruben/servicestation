package main

import (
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
