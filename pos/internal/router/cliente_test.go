package router

import (
	"bufio"
	"net"
	"testing"
	"time"

	"estacion/pos/internal/fcc"
)

func servidor(t *testing.T) (string, chan Mensaje) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rec := make(chan Mensaje, 16)
	go func() {
		c, err := l.Accept()
		l.Close()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		for {
			m, err := Leer(r)
			if err != nil {
				return
			}
			rec <- m
			if m.Evento == "REQ_GET_FUSION_VERSION" {
				c.Write(Codificar(Mensaje{Tipo: "POST", Evento: "RES_GET_FUSION_VERSION", Params: []string{"VER=5.9.9"}}))
			}
		}
	}()
	return l.Addr().String(), rec
}

func TestSuscribeYRecibe(t *testing.T) {
	addr, rec := servidor(t)
	c, err := Conectar(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Cerrar()
	if err := c.Suscribir("ALL"); err != nil {
		t.Fatal(err)
	}
	if m := <-rec; m.Tipo != "SUBSCRIBE" || m.Evento != "ALL" {
		t.Fatalf("%+v", m)
	}
	c.Enviar(Mensaje{Tipo: "POST", Evento: "REQ_GET_FUSION_VERSION"})
	select {
	case m := <-c.Mensajes:
		if m.Evento != "RES_GET_FUSION_VERSION" || m.Params[0] != "VER=5.9.9" {
			t.Fatalf("%+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sin respuesta")
	}
}

func TestCierreDelServidor(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	go func() { c, _ := l.Accept(); c.Close() }()
	c, err := Conectar(l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.Cerrado():
	case <-time.After(2 * time.Second):
		t.Fatal("no detectó el cierre")
	}
	if err := c.Enviar(Mensaje{Tipo: "POST", Evento: "X"}); err != fcc.ErrSinConexion {
		t.Fatalf("esperaba ErrSinConexion, got %v", err)
	}
}

func TestEcoPeriodico(t *testing.T) {
	addr, rec := servidor(t)
	c, _ := ConectarCon(addr, 20*time.Millisecond)
	defer c.Cerrar()
	select {
	case m := <-rec:
		if m.Tipo != "ECHO" {
			t.Fatalf("%+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sin ECHO")
	}
}

func TestAdaptadorNoVende(t *testing.T) {
	addr, _ := servidor(t)
	a, err := ConectarFCC(addr, "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Cerrar()
	if err := a.Autorizar(1, 10, "T", true, nil); err != fcc.ErrNoImplementado {
		t.Fatalf("got %v", err)
	}
}
