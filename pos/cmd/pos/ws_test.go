package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/venta"
)

func (e *entorno) ws(clave, tok string, desde string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	h.Set("X-Terminal-Key", clave)
	h.Set("Authorization", "Bearer "+tok)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/v1/eventos" + desde
	return websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: h})
}

type msg struct {
	Tipo    string         `json:"tipo"`
	Seq     uint64         `json:"seq"`
	Perdido bool           `json:"perdido"`
	Datos   map[string]any `json:"datos"`
}

func leerMsg(t *testing.T, c *websocket.Conn) msg {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var m msg
	if err := wsjson.Read(ctx, c, &m); err != nil {
		t.Fatalf("lectura ws: %v", err)
	}
	return m
}

func TestEventosSinSesionNoConecta(t *testing.T) {
	e := nuevoEntorno(t)
	if _, resp, err := e.ws(e.pista, "", ""); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("sin token debía dar 401: err=%v resp=%v", err, resp)
	}
}

func TestEventosCadaUnoVeLoSuyo(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	idA, tokA := e.usuario(g, "Pedro", "OPERARIO", "2468", e.pista)
	idB, _ := e.usuario(g, "Luis", "OPERARIO", "8642", e.pista2)

	cA, _, err := e.ws(e.pista, tokA, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cA.CloseNow()
	cG, _, err := e.ws(e.panel, g, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cG.CloseNow()
	if h := leerMsg(t, cA); h.Tipo != "hola" {
		t.Fatalf("esperaba hola: %+v", h)
	}
	leerMsg(t, cG)

	// venta de Luis, luego de Pedro: Pedro solo debe ver la suya; el gerente, ambas
	e.alm.Crear(&almacen.Venta{ID: "vb", RequestID: "rb", Cara: 3, Producto: 3, FormaPago: "efectivo", MontoPedido: 100, Token: "tb", Operador: idB, Terminal: "x"})
	e.alm.Crear(&almacen.Venta{ID: "va", RequestID: "ra", Cara: 2, Producto: 3, FormaPago: "efectivo", MontoPedido: 100, Token: "ta", Operador: idA, Terminal: "x"})
	e.alm.Transicion("va", venta.Autorizando, "", nil)

	if m := leerMsg(t, cA); m.Tipo != "venta.estado" || m.Datos["id"] != "va" || m.Datos["estado"] != "CREADA" {
		t.Fatalf("Pedro debía ver primero su venta creada: %+v", m)
	}
	if m := leerMsg(t, cA); m.Datos["estado"] != "AUTORIZANDO" {
		t.Fatalf("%+v", m)
	}
	var ids []any
	for i := 0; i < 3; i++ {
		ids = append(ids, leerMsg(t, cG).Datos["id"])
	}
	if ids[0] != "vb" || ids[1] != "va" || ids[2] != "va" {
		t.Fatalf("el gerente debía ver todo en orden: %v", ids)
	}
}

func TestEventosReconexionReenvia(t *testing.T) {
	e := nuevoEntorno(t)
	g := e.gerente()
	e.alm.Crear(&almacen.Venta{ID: "v1", RequestID: "r1", Cara: 1, Producto: 3, FormaPago: "efectivo", MontoPedido: 100, Token: "t1", Operador: "u", Terminal: "x"})
	e.alm.Transicion("v1", venta.Autorizando, "", nil)

	c, _, err := e.ws(e.panel, g, "")
	if err != nil {
		t.Fatal(err)
	}
	h := leerMsg(t, c)
	c.CloseNow()
	if h.Seq < 2 {
		t.Fatalf("seq %d", h.Seq)
	}
	// mientras estaba desconectado pasan dos cosas
	e.alm.Transicion("v1", venta.Autorizada, "", nil)
	e.alm.Transicion("v1", venta.Abierta, "", nil)

	c2, _, err := e.ws(e.panel, g, "?desde="+strconv.FormatUint(h.Seq, 10))
	if err != nil {
		t.Fatal(err)
	}
	defer c2.CloseNow()
	if h2 := leerMsg(t, c2); h2.Perdido {
		t.Fatal("no se perdió nada")
	}
	if m := leerMsg(t, c2); m.Datos["estado"] != "AUTORIZADA" || m.Seq != h.Seq+1 {
		t.Fatalf("%+v", m)
	}
	if m := leerMsg(t, c2); m.Datos["estado"] != "ABIERTA" {
		t.Fatalf("%+v", m)
	}
}
