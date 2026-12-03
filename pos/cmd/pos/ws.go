package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"estacion/pos/internal/acceso"
	"estacion/pos/internal/eventos"
)

// visible: los eventos globales los ve cualquiera; los de venta, su dueño o quien ve todas.
func visible(ses *acceso.Sesion, e eventos.Evento) bool {
	return e.Operador == "" || e.Operador == ses.Usuario.ID || ses.Tiene(acceso.VentaVerTodas)
}

// GET /v1/eventos?desde=N — WebSocket. Primer mensaje: {"tipo":"hola","seq":último,"perdido":bool}.
// Si perdido=true el cliente debe leer el estado por REST. Luego llegan los eventos con su seq.
func (a *api) eventosWS(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
	desde, _ := strconv.ParseUint(r.URL.Query().Get("desde"), 10, 64)
	bus := a.svc.Eventos()
	sub, atrasados, perdido := bus.Suscribir(desde)
	defer sub.Cerrar()

	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := c.CloseRead(r.Context()) // atiende cierre y pings del cliente

	escribir := func(v any) error {
		cx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return wsjson.Write(cx, c, v)
	}
	if escribir(map[string]any{"tipo": "hola", "seq": bus.Ultimo(), "perdido": perdido}) != nil {
		return
	}
	for _, e := range atrasados {
		if visible(ses, e) && escribir(e) != nil {
			return
		}
	}
	// la sesión puede cerrarse o vencer mientras el socket sigue abierto
	revisar := time.NewTicker(30 * time.Second)
	defer revisar.Stop()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-sub.C:
			if !ok {
				c.Close(websocket.StatusTryAgainLater, "consumidor lento: reconectar con desde")
				return
			}
			if visible(ses, e) && escribir(e) != nil {
				return
			}
		case <-revisar.C:
			if _, err := a.acc.Autenticar(r.Header.Get("X-Terminal-Key"), token(r)); err != nil {
				c.Close(websocket.StatusPolicyViolation, "sesión cerrada")
				return
			}
		case <-ping.C:
			cx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := c.Ping(cx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

// ticketsWS: el navegador no puede poner cabeceras en un WebSocket. Con la sesión ya abierta pide un
// ticket de un solo uso y corta vida; el ticket nunca vale como sesión en otra ruta.
const ticketWSVida = 30 * time.Second

type ticketWS struct {
	clave, tok string
	vence      time.Time
}

type ticketsWS struct {
	mu sync.Mutex
	m  map[string]ticketWS
}

func (t *ticketsWS) nuevo(clave, tok string) string {
	b := make([]byte, 24)
	rand.Read(b)
	id := base64.RawURLEncoding.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]ticketWS{}
	}
	ahora := time.Now()
	for k, v := range t.m {
		if ahora.After(v.vence) {
			delete(t.m, k)
		}
	}
	t.m[id] = ticketWS{clave, tok, ahora.Add(ticketWSVida)}
	return id
}

func (t *ticketsWS) canjear(id string) (clave, tok string, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, hay := t.m[id]
	delete(t.m, id)
	if !hay || time.Now().After(v.vence) {
		return "", "", false
	}
	return v.clave, v.tok, true
}
