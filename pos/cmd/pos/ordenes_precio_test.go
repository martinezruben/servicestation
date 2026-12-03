package main

import (
	"testing"
	"time"

	"estacion/pos/internal/almacen"
)

func TestOrdenesDePrecioPorAPI(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	_, tokOp := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	cuerpo := func(id string, extra map[string]any) map[string]any {
		m := map[string]any{"id": id, "items": []any{map[string]any{"producto": 3, "nombre": "Gasolina Premium", "precio": 295.5}}}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	if c, _, _ := e.llamar("POST", "/v1/precios/ordenes", e.pista, "", cuerpo("o1", nil)); c != 401 {
		t.Errorf("sin sesión: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/precios/ordenes", e.pista, tokOp, cuerpo("o1", nil)); c != 403 {
		t.Errorf("el operario no crea órdenes: %d", c)
	}
	// inmediata
	c, m, _ := e.llamar("POST", "/v1/precios/ordenes", e.panel, g, cuerpo("o1", nil))
	if c != 201 || m["estado"] != "RECIBIDA" || m["origen"] != "host" || m["aplicar_en"] != nil {
		t.Fatalf("crear inmediata: %d %v", c, m)
	}
	// repetir el id (reintento del host) devuelve la original y no la duplica
	c, m, _ = e.llamar("POST", "/v1/precios/ordenes", e.panel, g, cuerpo("o1", map[string]any{"items": []any{map[string]any{"producto": 3, "precio": 1}}}))
	if c != 200 || m["items"].([]any)[0].(map[string]any)["precio"] != 295.5 {
		t.Fatalf("idempotente: %d %v", c, m)
	}
	// programada con hora y zona
	hora := time.Now().Add(48 * time.Hour).Format(time.RFC3339)
	c, m, _ = e.llamar("POST", "/v1/precios/ordenes", e.panel, g, cuerpo("o2", map[string]any{"aplicar_en": hora}))
	if c != 201 || m["aplicar_en"] == nil {
		t.Fatalf("crear programada: %d %v", c, m)
	}
	// inválidas
	for nombre, malo := range map[string]map[string]any{
		"sin id":        cuerpo("", nil),
		"sin items":     {"id": "x", "items": []any{}},
		"precio 0":      {"id": "x", "items": []any{map[string]any{"producto": 3, "precio": 0}}},
		"hora sin zona": cuerpo("x", map[string]any{"aplicar_en": "2026-12-25T06:00:00"}),
	} {
		if c, _, _ := e.llamar("POST", "/v1/precios/ordenes", e.panel, g, malo); c != 400 {
			t.Errorf("%s debía dar 400: %d", nombre, c)
		}
	}
	// consultar
	c, m, _ = e.llamar("GET", "/v1/precios/ordenes/o2", e.panel, g, nil)
	if c != 200 || m["id"] != "o2" {
		t.Errorf("GET orden: %d %v", c, m)
	}
	c, m, _ = e.llamar("GET", "/v1/precios/ordenes", e.panel, g, nil)
	if os, _ := m["ordenes"].([]any); c != 200 || len(os) != 2 {
		t.Errorf("listado: %d %v", c, m)
	}
	c, m, _ = e.llamar("GET", "/v1/precios/ordenes?estado=CANCELADA", e.panel, g, nil)
	if os, _ := m["ordenes"].([]any); c != 200 || len(os) != 0 {
		t.Errorf("filtro por estado: %d %v", c, m)
	}
	if c, _, _ := e.llamar("GET", "/v1/precios/ordenes", e.pista, tokOp, nil); c != 403 {
		t.Errorf("el operario no lista órdenes: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/precios/ordenes/nada", e.panel, g, nil); c != 404 {
		t.Errorf("inexistente: %d", c)
	}
	// cancelar: programada sí (y es idempotente); aplicada no
	for i := 0; i < 2; i++ {
		if c, m, _ := e.llamar("DELETE", "/v1/precios/ordenes/o2", e.panel, g, nil); c != 200 || m["estado"] != "CANCELADA" {
			t.Errorf("cancelar #%d: %d %v", i, c, m)
		}
	}
	e.alm.ActualizarOrden("o1", []string{almacen.OrdRecibida}, almacen.OrdAplicada, nil)
	if c, _, _ := e.llamar("DELETE", "/v1/precios/ordenes/o1", e.panel, g, nil); c != 409 {
		t.Errorf("una aplicada no se cancela: %d", c)
	}
	if c, _, _ := e.llamar("DELETE", "/v1/precios/ordenes/nada", e.panel, g, nil); c != 404 {
		t.Errorf("cancelar inexistente: %d", c)
	}
}
