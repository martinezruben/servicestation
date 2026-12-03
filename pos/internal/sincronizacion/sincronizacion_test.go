package sincronizacion

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/servicio"
)

// hostFalso responde con lo que se le programe y guarda lo que recibe.
type hostFalso struct {
	mu        sync.Mutex
	respuesta Respuesta
	status    int
	recibidas []Solicitud
	clave     string
}

func (h *hostFalso) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+h.clave || r.URL.Path != "/v1/sync" {
		w.WriteHeader(401)
		return
	}
	var s Solicitud
	json.NewDecoder(r.Body).Decode(&s)
	h.recibidas = append(h.recibidas, s)
	if h.status != 0 {
		w.WriteHeader(h.status)
		return
	}
	json.NewEncoder(w).Encode(h.respuesta)
}

func montar(t *testing.T) (*Cliente, *hostFalso, *servicio.Servicio, *almacen.Almacen) {
	t.Helper()
	alm, err := almacen.Abrir(filepath.Join(t.TempDir(), "pos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { alm.Cerrar() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := servicio.Nuevo(servicio.Config{DirFCC: "127.0.0.1:1", App: "POS1", WS: "POS01"}, alm, log)
	h := &hostFalso{clave: "k1"}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := Nuevo(Config{URL: srv.URL, Clave: "k1", Estacion: "EST01"}, svc, alm, log)
	if err != nil {
		t.Fatal(err)
	}
	return c, h, svc, alm
}

func TestRecibeOrdenYGuardaCursor(t *testing.T) {
	c, h, svc, alm := montar(t)
	futuro := time.Now().Add(2 * time.Hour).UTC()
	h.respuesta = Respuesta{Cursor: "7", IntervaloSeg: 60, Ordenes: []OrdenHost{
		{ID: "h-1", AplicarEn: &futuro, Items: []almacen.ItemPrecio{{Producto: 3, Precio: 250.5}}}}}
	if err := c.Ciclo(context.Background()); err != nil {
		t.Fatal(err)
	}
	o, err := svc.Orden("h-1")
	if err != nil || o.Origen != "host" || o.AplicarEn == nil {
		t.Fatalf("orden: %+v %v", o, err)
	}
	if cur, _ := alm.SyncGet(claveCursor); cur != "7" {
		t.Fatalf("cursor %q", cur)
	}
	if c.intervalo != 60*time.Second {
		t.Fatalf("intervalo %v", c.intervalo)
	}
	// siguiente ciclo manda el cursor y el resultado pendiente de h-1
	h.respuesta = Respuesta{Cursor: "7"}
	if err := c.Ciclo(context.Background()); err != nil {
		t.Fatal(err)
	}
	s := h.recibidas[1]
	if s.Cursor != "7" || len(s.Resultados) != 1 || s.Resultados[0].OrdenID != "h-1" {
		t.Fatalf("solicitud: %+v", s)
	}
}

func TestResultadoSeReenvíaHastaElAck(t *testing.T) {
	c, h, _, _ := montar(t)
	h.respuesta = Respuesta{Cursor: "1", Ordenes: []OrdenHost{{ID: "h-2", Items: []almacen.ItemPrecio{{Producto: 3, Precio: 1}}}}}
	c.Ciclo(context.Background())
	h.respuesta = Respuesta{Cursor: "1"}
	for i := 0; i < 2; i++ { // sin ack, vuelve a salir
		c.Ciclo(context.Background())
		if n := len(h.recibidas[len(h.recibidas)-1].Resultados); n != 1 {
			t.Fatalf("ciclo %d: %d resultados", i, n)
		}
	}
	est := h.recibidas[len(h.recibidas)-1].Resultados[0].Estado
	h.respuesta = Respuesta{Cursor: "1", Ack: []Ack{{OrdenID: "h-2", Estado: est}}}
	c.Ciclo(context.Background())
	c.Ciclo(context.Background())
	if n := len(h.recibidas[len(h.recibidas)-1].Resultados); n != 0 {
		t.Fatalf("tras el ack aún salen %d", n)
	}
}

func TestCancelarDelHost(t *testing.T) {
	c, h, svc, _ := montar(t)
	futuro := time.Now().Add(time.Hour).UTC()
	h.respuesta = Respuesta{Cursor: "1", Ordenes: []OrdenHost{{ID: "h-3", AplicarEn: &futuro, Items: []almacen.ItemPrecio{{Producto: 3, Precio: 9}}}}}
	c.Ciclo(context.Background())
	h.respuesta = Respuesta{Cursor: "2", Cancelar: []string{"h-3", "no-existe"}}
	if err := c.Ciclo(context.Background()); err != nil {
		t.Fatal(err)
	}
	if o, _ := svc.Orden("h-3"); o.Estado != almacen.OrdCancelada {
		t.Fatalf("estado %s", o.Estado)
	}
}

func TestOrdenInvalidaNoDetieneLasDemas(t *testing.T) {
	c, h, svc, _ := montar(t)
	h.respuesta = Respuesta{Cursor: "3", Ordenes: []OrdenHost{
		{ID: "malo", Items: []almacen.ItemPrecio{{Producto: 3, Precio: -5}}},
		{ID: "bueno", Items: []almacen.ItemPrecio{{Producto: 3, Precio: 5}}}}}
	if err := c.Ciclo(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Orden("bueno"); err != nil {
		t.Fatal("la buena no se guardó")
	}
	if _, err := svc.Orden("malo"); err == nil {
		t.Fatal("la mala se guardó")
	}
	c.Ciclo(context.Background())
	if r := h.recibidas[1].Rechazadas; len(r) != 1 || r[0].OrdenID != "malo" {
		t.Fatalf("rechazadas: %+v", r)
	}
}

func TestErrorDelHostNoAvanzaElCursor(t *testing.T) {
	c, h, _, alm := montar(t)
	h.status = 500
	if err := c.Ciclo(context.Background()); err == nil {
		t.Fatal("esperaba error")
	}
	h.status = 0
	h.clave = "otra" // clave incorrecta
	if err := c.Ciclo(context.Background()); err == nil {
		t.Fatal("esperaba 401")
	}
	if cur, _ := alm.SyncGet(claveCursor); cur != "" {
		t.Fatalf("cursor %q", cur)
	}
}

func TestExigeHTTPSSalvoLocalhost(t *testing.T) {
	alm, _ := almacen.Abrir(filepath.Join(t.TempDir(), "p.db"))
	defer alm.Cerrar()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := servicio.Nuevo(servicio.Config{DirFCC: "127.0.0.1:1"}, alm, log)
	for url, ok := range map[string]bool{
		"https://host.ejemplo.do": true, "http://127.0.0.1:9000": true, "http://localhost:9": true,
		"http://host.ejemplo.do": false, "http://10.0.0.5": false, "ftp://x": false, "": false,
	} {
		_, err := Nuevo(Config{URL: url, Clave: "k", Estacion: "E"}, svc, alm, log)
		if (err == nil) != ok {
			t.Errorf("%q: err=%v", url, err)
		}
	}
}

func TestEjecutarUsaElIntervaloQuePideElHost(t *testing.T) {
	c, h, _, _ := montar(t)
	c.intervalo = time.Hour // si ignorara el intervalo del host, el segundo ciclo nunca llegaría
	h.respuesta = Respuesta{Cursor: "1", IntervaloSeg: 5}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Ejecutar(ctx)
	time.Sleep(6500 * time.Millisecond)
	h.mu.Lock()
	n := len(h.recibidas)
	h.mu.Unlock()
	if n < 2 {
		t.Fatalf("solo %d ciclos", n)
	}
}
