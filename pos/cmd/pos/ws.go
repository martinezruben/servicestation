package main

import (
	"context"
	"net/http"
	"strconv"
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
