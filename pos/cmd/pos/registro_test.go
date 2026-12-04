package main

import "testing"

// terminal dada de alta por el BOS (pendiente de registro), sin pasar por el desactivado de las locales
func (e *entorno) terminalPendiente(id, disp, ip string) {
	e.t.Helper()
	if _, err := e.alm.DB().Exec(`INSERT INTO terminales(id,nombre,tipo,clave_hash,activa,ip,dispositivo,registrada,version,origen,creada)
		VALUES(?,?,?,?,1,?,?,0,1,'bos','2026-12-04T00:00:00Z')`, id, "Pista "+id, "pista", "pendiente:"+id, ip, disp); err != nil {
		e.t.Fatal(err)
	}
}

func TestRegistrarTerminalPorCodigoPorAPI(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	e.terminalPendiente("t-bos", "serial:ABC", "127.0.0.1")

	// sin permiso: un operario no genera códigos
	_, tokOp := e.usuario(g, "Maria", "OPERARIO", "1357", e.pista2)
	if c, _, _ := e.llamar("POST", "/v1/terminales/t-bos/codigo", e.pista2, tokOp, nil); c != 403 {
		t.Fatalf("operario: %d", c)
	}
	// una terminal pendiente no sirve ni con la clave de relleno
	if c, _, _ := e.llamar("POST", "/v1/sesion", "pendiente:t-bos", "", map[string]string{"pin": "2461"}); c != 401 {
		t.Fatalf("pendiente no entra: %d", c)
	}
	// el gerente pulsa "Registrar esta terminal"
	c, m, _ := e.llamar("POST", "/v1/terminales/t-bos/codigo", e.panel, g, nil)
	codigo, _ := m["codigo"].(string)
	if c != 201 || len(codigo) != 6 {
		t.Fatalf("código: %d %v", c, m)
	}
	// código malo → 401 CODIGO_INVALIDO; dispositivo desconocido → 404
	if c, m, _ := e.llamar("POST", "/v1/terminales/registro", "", "", map[string]string{"dispositivo": "serial:ABC", "codigo": "999999"}); c != 401 || m["codigo"] != "CODIGO_INVALIDO" {
		t.Fatalf("código malo: %d %v", c, m)
	}
	if c, m, _ := e.llamar("POST", "/v1/terminales/registro", "", "", map[string]string{"dispositivo": "serial:X", "codigo": codigo}); c != 404 || m["codigo"] != "TERMINAL_NO_DADA_DE_ALTA" {
		t.Fatalf("desconocida: %d %v", c, m)
	}
	// la terminal teclea el código
	c, m, _ = e.llamar("POST", "/v1/terminales/registro", "", "", map[string]string{"dispositivo": "serial:ABC", "codigo": codigo})
	clave, _ := m["clave"].(string)
	if c != 201 || clave == "" {
		t.Fatalf("registro: %d %v", c, m)
	}
	if tok := e.login(clave, "2461"); tok == "" {
		t.Fatal("la terminal registrada debe entrar")
	}
	// el código ya no sirve
	if c, _, _ := e.llamar("POST", "/v1/terminales/registro", "", "", map[string]string{"dispositivo": "serial:ABC", "codigo": codigo}); c != 401 {
		t.Fatalf("reuso: %d", c)
	}
	// y la lista muestra el estado
	_, _, _ = e.llamar("GET", "/v1/terminales", e.panel, g, nil)
}

func TestIPDeLaTerminalEsObligatoria(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	// IP registrada en el BOS distinta de la del equipo (las pruebas llegan desde 127.0.0.1)
	e.terminalPendiente("t-otra", "serial:Z", "10.9.9.9")
	_, m, _ := e.llamar("POST", "/v1/terminales/t-otra/codigo", e.panel, g, nil)
	if c, m, _ := e.llamar("POST", "/v1/terminales/registro", "", "", map[string]string{"dispositivo": "serial:Z", "codigo": m["codigo"].(string)}); c != 403 || m["codigo"] != "IP_NO_COINCIDE" {
		t.Fatalf("registro desde otra IP: %d %v", c, m)
	}
	// una terminal ya registrada que cambia de IP deja de servir desde la IP anterior
	e.terminalPendiente("t-1", "serial:A", "127.0.0.1")
	_, m, _ = e.llamar("POST", "/v1/terminales/t-1/codigo", e.panel, g, nil)
	_, r, _ := e.llamar("POST", "/v1/terminales/registro", "", "", map[string]string{"dispositivo": "serial:A", "codigo": m["codigo"].(string)})
	clave := r["clave"].(string)
	tok := e.login(clave, "2461")
	if _, err := e.alm.DB().Exec(`UPDATE terminales SET ip='10.9.9.9' WHERE id='t-1'`); err != nil {
		t.Fatal(err)
	}
	if c, m, _ := e.llamar("GET", "/v1/sesion", clave, tok, nil); c != 403 || m["codigo"] != "IP_NO_COINCIDE" {
		t.Fatalf("sesión desde IP distinta: %d %v", c, m)
	}
	if c, m, _ := e.llamar("POST", "/v1/sesion", clave, "", map[string]string{"pin": "2461"}); c != 403 || m["codigo"] != "IP_NO_COINCIDE" {
		t.Fatalf("login desde IP distinta: %d %v", c, m)
	}
}
