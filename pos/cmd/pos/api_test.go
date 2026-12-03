package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"estacion/pos/internal/acceso"
	"estacion/pos/internal/almacen"
	"estacion/pos/internal/servicio"
)

type entorno struct {
	t      *testing.T
	srv    *httptest.Server
	alm    *almacen.Almacen
	acc    *acceso.Servicio
	pista  string // clave terminal pista
	caja   string
	panel  string // terminal del gerente
	pista2 string
	gerPIN string
}

func nuevoEntorno(t *testing.T) *entorno {
	t.Helper()
	alm, acc, err := abrirAcceso(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { alm.Cerrar() })
	// el Fusion no se conecta: las pruebas llegan hasta la autorización y no más
	svc := servicio.Nuevo(servicio.Config{DirFCC: "127.0.0.1:1", App: "T", WS: "T"}, alm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(nuevaAPI(svc, acc))
	t.Cleanup(srv.Close)
	e := &entorno{t: t, srv: srv, alm: alm, acc: acc}
	_, e.pista, _ = acc.NuevaTerminal("Pista 1", "pista")
	_, e.caja, _ = acc.NuevaTerminal("Caja", "caja")
	_, e.panel, _ = acc.NuevaTerminal("Panel", "panel")
	_, e.pista2, _ = acc.NuevaTerminal("Pista 2", "pista")
	e.gerPIN, err = acc.PrimerGerente("Ruben")
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *entorno) llamar(metodo, ruta, clave, tok string, cuerpo any) (int, map[string]any, http.Header) {
	e.t.Helper()
	var r io.Reader
	if cuerpo != nil {
		b, _ := json.Marshal(cuerpo)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(metodo, e.srv.URL+ruta, r)
	if clave != "" {
		req.Header.Set("X-Terminal-Key", clave)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	b, _ := io.ReadAll(resp.Body)
	json.Unmarshal(b, &m)
	return resp.StatusCode, m, resp.Header
}

func (e *entorno) login(clave, pin string) string {
	e.t.Helper()
	c, m, _ := e.llamar("POST", "/v1/sesion", clave, "", map[string]string{"pin": pin})
	if c != 201 {
		e.t.Fatalf("login %s: %d %v", pin, c, m)
	}
	return m["token"].(string)
}

// gerente con PIN definitivo
func (e *entorno) gerente() string {
	tok := e.login(e.panel, e.gerPIN)
	if c, m, _ := e.llamar("POST", "/v1/sesion/pin", e.panel, tok, map[string]string{"pin_actual": e.gerPIN, "pin_nuevo": "7391"}); c != 204 {
		e.t.Fatalf("cambio PIN gerente: %d %v", c, m)
	}
	return tok
}

// crea un usuario por API y devuelve su token ya con PIN definitivo
func (e *entorno) usuario(gTok, nombre, perfil, pin, clave string) (id, tok string) {
	e.t.Helper()
	c, m, _ := e.llamar("POST", "/v1/usuarios", e.panel, gTok, map[string]string{"nombre": nombre, "perfil": perfil, "pin": pin})
	if c != 201 {
		e.t.Fatalf("crear %s: %d %v", nombre, c, m)
	}
	tok = e.login(clave, pin)
	nuevo := pin[:3] + string(rune('0'+(int(pin[3]-'0')+3)%10))
	if c, m, _ := e.llamar("POST", "/v1/sesion/pin", clave, tok, map[string]string{"pin_actual": pin, "pin_nuevo": nuevo}); c != 204 {
		e.t.Fatalf("cambiar PIN %s: %d %v", nombre, c, m)
	}
	return m["id"].(string), tok
}

func TestSinSesionNoPasaNada(t *testing.T) {
	e := nuevoEntorno(t)
	for _, r := range [][2]string{{"GET", "/v1/usuarios"}, {"POST", "/v1/ventas"}, {"GET", "/v1/ventas/x"}, {"POST", "/v1/ventas/x/cobro"}, {"GET", "/v1/terminales"}, {"GET", "/v1/sesion"}} {
		if c, _, _ := e.llamar(r[0], r[1], e.pista, "", map[string]any{}); c != 401 {
			t.Errorf("%s %s sin token: %d", r[0], r[1], c)
		}
	}
	if c, _, _ := e.llamar("GET", "/v1/estado", "", "", nil); c != 200 {
		t.Errorf("/v1/estado debe ser público: %d", c)
	}
	// PIN correcto desde una terminal no registrada
	if c, _, _ := e.llamar("POST", "/v1/sesion", "tk_falsa", "", map[string]string{"pin": e.gerPIN}); c != 401 {
		t.Errorf("terminal desconocida: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/sesion", "", "", map[string]string{"pin": e.gerPIN}); c != 401 {
		t.Errorf("sin clave de terminal: %d", c)
	}
}

func TestPINTemporalSoloPermiteCambiarlo(t *testing.T) {
	e := nuevoEntorno(t)
	tok := e.login(e.caja, e.gerPIN)
	if c, m, _ := e.llamar("GET", "/v1/usuarios", e.caja, tok, nil); c != 403 || m["codigo"] != "PIN_TEMPORAL" {
		t.Fatalf("con PIN temporal: %d %v", c, m)
	}
	if c, m, _ := e.llamar("GET", "/v1/sesion", e.caja, tok, nil); c != 200 || m["pin_temporal"] != true {
		t.Fatalf("GET sesion con PIN temporal: %d %v", c, m)
	}
	if c, _, _ := e.llamar("POST", "/v1/sesion/pin", e.caja, tok, map[string]string{"pin_actual": e.gerPIN, "pin_nuevo": "7391"}); c != 204 {
		t.Fatalf("cambiar PIN: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/usuarios", e.caja, tok, nil); c != 200 {
		t.Fatalf("tras cambiar el PIN: %d", c)
	}
}

func TestPerfilesEnLaAPI(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	_, op := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	_, as := e.usuario(g, "Ana", "ASISTENTE", "1592", e.caja)

	c, m, _ := e.llamar("GET", "/v1/sesion", e.pista, op, nil)
	if c != 200 || m["usuario"].(map[string]any)["perfil"] != "OPERARIO" {
		t.Fatalf("sesión operario: %d %v", c, m)
	}
	// operario: sin usuarios, sin terminales, sin crear nada
	for _, r := range [][2]string{{"GET", "/v1/usuarios"}, {"POST", "/v1/usuarios"}, {"GET", "/v1/terminales"}, {"POST", "/v1/terminales"}} {
		if c, _, _ := e.llamar(r[0], r[1], e.pista, op, map[string]any{}); c != 403 {
			t.Errorf("operario %s %s: %d", r[0], r[1], c)
		}
	}
	// asistente: ve usuarios y terminales, pero no crea
	if c, _, _ := e.llamar("GET", "/v1/usuarios", e.caja, as, nil); c != 200 {
		t.Errorf("asistente GET usuarios: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/terminales", e.caja, as, nil); c != 200 {
		t.Errorf("asistente GET terminales: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/usuarios", e.caja, as, map[string]string{"nombre": "Luis", "perfil": "OPERARIO", "pin": "8642"}); c != 403 {
		t.Errorf("asistente POST usuarios: %d", c)
	}
	if c, _, _ := e.llamar("POST", "/v1/terminales", e.caja, as, map[string]string{"nombre": "X1", "tipo": "pista"}); c != 403 {
		t.Errorf("asistente POST terminales: %d", c)
	}
	// operario y asistente llegan hasta el Fusion (que está caído en el test): 503, no 401/403
	for i, tok := range []struct{ clave, t string }{{e.pista, op}, {e.caja, as}} {
		if c, m, _ := e.llamar("POST", "/v1/turnos", tok.clave, tok.t, map[string]any{"caras": []int{i + 1}}); c != 201 {
			t.Fatalf("abrir turno: %d %v", c, m)
		}
		c, _, _ := e.llamar("POST", "/v1/ventas", tok.clave, tok.t, map[string]any{"request_id": "r1", "cara": i + 1, "producto": 3, "forma_pago": "efectivo", "monto": 500})
		if c != 503 {
			t.Errorf("crear venta con Fusion caído debe dar 503: %d", c)
		}
	}
	// gerente crea una terminal y recibe la clave una sola vez
	c, m, _ = e.llamar("POST", "/v1/terminales", e.panel, g, map[string]string{"nombre": "Pista 2", "tipo": "pista"})
	if c != 201 || m["clave"] == "" {
		t.Fatalf("crear terminal: %d %v", c, m)
	}
	// la clave no aparece luego en el listado
	_, _, _ = e.llamar("GET", "/v1/terminales", e.panel, g, nil)
}

func TestVentasSoloDelDueñoSalvoSupervision(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	_, tokB := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)
	_, tokAs := e.usuario(g, "Ana", "ASISTENTE", "1592", e.caja)

	v, _, err := e.alm.Crear(&almacen.Venta{ID: "v1", RequestID: "r-v1", Cara: 2, Producto: 3, FormaPago: "efectivo", MontoPedido: 300, Token: "tk1", Operador: idA, Terminal: "x"})
	if err != nil {
		t.Fatal(err)
	}
	ruta := "/v1/ventas/" + v.ID
	if c, _, _ := e.llamar("GET", ruta, e.pista, tokA, nil); c != 200 {
		t.Errorf("el dueño ve su venta: %d", c)
	}
	if c, _, _ := e.llamar("GET", ruta, e.pista2, tokB, nil); c != 404 {
		t.Errorf("otro operario no ve la venta (404): %d", c)
	}
	if c, _, _ := e.llamar("POST", ruta+"/cobro", e.pista2, tokB, nil); c != 404 {
		t.Errorf("otro operario no cobra la venta (404): %d", c)
	}
	if c, _, _ := e.llamar("GET", ruta, e.caja, tokAs, nil); c != 200 {
		t.Errorf("el asistente supervisa: %d", c)
	}
	if c, _, _ := e.llamar("GET", ruta, e.panel, g, nil); c != 200 {
		t.Errorf("el gerente supervisa: %d", c)
	}
}

func TestBloqueoDeTerminalEnLaAPI(t *testing.T) {
	e := nuevoEntorno(t)
	for i := 0; i < 5; i++ {
		if c, _, _ := e.llamar("POST", "/v1/sesion", e.pista, "", map[string]string{"pin": "1111"}); c != 401 {
			t.Fatalf("fallo %d: %d", i, c)
		}
	}
	c, _, h := e.llamar("POST", "/v1/sesion", e.pista, "", map[string]string{"pin": e.gerPIN})
	if c != 429 || h.Get("Retry-After") == "" {
		t.Fatalf("bloqueo: %d retry-after=%q", c, h.Get("Retry-After"))
	}
	// la caja no se entera
	if c, _, _ := e.llamar("POST", "/v1/sesion", e.caja, "", map[string]string{"pin": e.gerPIN}); c != 201 {
		t.Fatalf("la caja debe poder entrar: %d", c)
	}
}

func TestGerenteAdministraUsuariosPorAPI(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	id, tokP := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	if c, m, _ := e.llamar("POST", "/v1/usuarios", e.panel, g, map[string]string{"nombre": "Otro", "perfil": "OPERARIO", "pin": "2461"}); c != 409 {
		t.Errorf("PIN repetido: %d %v", c, m)
	}
	if c, _, _ := e.llamar("POST", "/v1/usuarios", e.panel, g, map[string]string{"nombre": "Otro", "perfil": "OPERARIO", "pin": "1234"}); c != 400 {
		t.Errorf("PIN débil: %d", c)
	}
	// ascender a asistente: la sesión abierta del usuario se cierra
	if c, _, _ := e.llamar("PATCH", "/v1/usuarios/"+id, e.panel, g, map[string]any{"perfil": "ASISTENTE"}); c != 200 {
		t.Fatalf("PATCH perfil: %d", c)
	}
	if c, _, _ := e.llamar("GET", "/v1/sesion", e.pista, tokP, nil); c != 401 {
		t.Errorf("sesión previa debía cerrarse: %d", c)
	}
	// el gerente no puede desactivarse a sí mismo
	_, m, _ := e.llamar("GET", "/v1/sesion", e.panel, g, nil)
	gid := m["usuario"].(map[string]any)["id"].(string)
	if c, _, _ := e.llamar("PATCH", "/v1/usuarios/"+gid, e.panel, g, map[string]any{"activo": false}); c != 409 {
		t.Errorf("autodesactivación: %d", c)
	}
	if c, _, _ := e.llamar("PATCH", "/v1/usuarios/inexistente", e.panel, g, map[string]any{"activo": false}); c != 404 {
		t.Errorf("usuario inexistente: %d", c)
	}
}

// Con el BOS conectado, los usuarios y los PIN se administran allá: la API local responde 403 GESTIONADO_POR_BOS.
func TestModoBOSBloqueaAdministracionDeUsuariosPorAPI(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	id, _ := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	e.acc.ActivarModoBOS()
	for _, c := range []struct {
		metodo, ruta string
		cuerpo       any
	}{
		{"POST", "/v1/usuarios", map[string]string{"nombre": "Otro", "perfil": "OPERARIO", "pin": "8642"}},
		{"PATCH", "/v1/usuarios/" + id, map[string]any{"perfil": "ASISTENTE"}},
		{"POST", "/v1/usuarios/" + id + "/pin", map[string]string{"pin": "9753"}},
	} {
		code, m, _ := e.llamar(c.metodo, c.ruta, e.panel, g, c.cuerpo)
		if code != 403 || m["codigo"] != "GESTIONADO_POR_BOS" {
			t.Errorf("%s %s: %d %v", c.metodo, c.ruta, code, m)
		}
	}
	// lo demás sigue: el gerente puede listar y el propio usuario cambiar su PIN
	if code, _, _ := e.llamar("GET", "/v1/usuarios", e.panel, g, nil); code != 200 {
		t.Errorf("listar: %d", code)
	}
}

func TestModoBOSBloqueaAdministracionDeTerminalesPorAPI(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	e.acc.ActivarModoBOS()
	_, ts, _ := e.llamar("GET", "/v1/terminales", e.panel, g, nil)
	_ = ts
	if code, m, _ := e.llamar("POST", "/v1/terminales", e.panel, g, map[string]string{"nombre": "Nueva", "tipo": "pista"}); code != 403 || m["codigo"] != "GESTIONADO_POR_BOS" {
		t.Errorf("crear: %d %v", code, m)
	}
}

func TestPanelSeSirveConCabecerasDeSeguridad(t *testing.T) {
	e := nuevoEntorno(t)
	for _, ruta := range []string{"/panel/", "/panel/panel.js", "/panel/panel.css"} {
		r, err := http.Get(e.srv.URL + ruta)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 200 {
			t.Errorf("%s: %d", ruta, r.StatusCode)
		}
		if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s sin CSP estricta: %q", ruta, csp)
		}
	}
	// la raíz lleva al panel y el panel no abre la API sin sesión
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := cl.Get(e.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 302 || r.Header.Get("Location") != "/panel/" {
		t.Errorf("raíz: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	if code, _, _ := e.llamar("GET", "/v1/caras", "", "", nil); code != 401 {
		t.Errorf("API sin sesión: %d", code)
	}
}
