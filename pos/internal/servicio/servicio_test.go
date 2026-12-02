package servicio

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/venta"
)

func libre(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a := l.Addr().String()
	l.Close()
	return a
}

func arrancarSim(t *testing.T, addr string) {
	bin := filepath.Join(t.TempDir(), "sim")
	b := exec.Command("go", "build", "-o", bin, ".")
	b.Dir = "../../../simuladores/fcc"
	if out, err := b.CombinedOutput(); err != nil {
		t.Fatalf("compilar simulador: %v\n%s", err, out)
	}
	cmd := exec.Command(bin, "-escuchar", addr)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 50; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("el simulador no arrancó")
}

func nuevoServicio(t *testing.T, addr string) (*Servicio, *almacen.Almacen) {
	alm, err := almacen.Abrir(filepath.Join(t.TempDir(), "pos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { alm.Cerrar() })
	s := Nuevo(Config{DirFCC: addr, App: "POS1", WS: "POS01"}, alm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Arrancar(ctx)
	for i := 0; i < 100 && !s.Conectado(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !s.Conectado() {
		t.Fatal("no conectó con el simulador")
	}
	return s, alm
}

func esperar(t *testing.T, s *Servicio, id string, e venta.Estado) *almacen.Venta {
	for i := 0; i < 150; i++ {
		v, _ := s.Obtener(id)
		if v != nil && v.Estado == e {
			return v
		}
		time.Sleep(100 * time.Millisecond)
	}
	v, _ := s.Obtener(id)
	t.Fatalf("la venta no llegó a %s (está en %v)", e, v)
	return nil
}

func TestVentaCompleta(t *testing.T) {
	if os.Getenv("CORTO") != "" {
		t.Skip()
	}
	addr := libre(t)
	arrancarSim(t, addr)
	s, alm := nuevoServicio(t, addr)

	v, err := s.CrearVenta(Pedido{RequestID: "r1", Cara: 2, Producto: 6, FormaPago: "efectivo", Monto: 50, Operador: "juan", Terminal: "T1"})
	if err != nil {
		t.Fatal(err)
	}
	// idempotencia: el mismo request_id devuelve la misma venta
	v2, err := s.CrearVenta(Pedido{RequestID: "r1", Cara: 2, Producto: 6, FormaPago: "efectivo", Monto: 50})
	if err != nil || v2.ID != v.ID {
		t.Fatalf("idempotencia: %v %v", v2, err)
	}
	// la cara está reservada para otra venta mientras dura ésta
	if _, err := s.CrearVenta(Pedido{RequestID: "r2", Cara: 2, Producto: 6, FormaPago: "efectivo", Monto: 10}); err != almacen.ErrCaraOcupada {
		t.Fatalf("esperaba cara ocupada, obtuvo %v", err)
	}
	c := esperar(t, s, v.ID, venta.Colgada)
	if c.Monto != 50 || c.Volumen != 10 || c.Manguera != 2 {
		t.Fatalf("datos de la venta: %+v", c)
	}
	if c.LecturaFin-c.LecturaIni < 9.99 || c.LecturaFin-c.LecturaIni > 10.01 || c.Anomalia != "" {
		t.Fatalf("lecturas: ini=%v fin=%v anomalia=%q", c.LecturaIni, c.LecturaFin, c.Anomalia)
	}
	k, err := s.Cobrar(v.ID)
	if err != nil || k.Estado != venta.Cerrada {
		t.Fatalf("cobro: %v %v", k, err)
	}
	// cobrar dos veces no duplica nada
	if k2, err := s.Cobrar(v.ID); err != nil || k2.Estado != venta.Cerrada {
		t.Fatalf("segundo cobro: %v %v", k2, err)
	}
	// la cara queda libre para otra venta
	if _, err := s.CrearVenta(Pedido{RequestID: "r3", Cara: 2, Producto: 6, FormaPago: "efectivo", Monto: 10}); err != nil {
		t.Fatalf("la cara debía quedar libre: %v", err)
	}
	if ev := alm.Eventos(v.ID); len(ev) < 5 {
		t.Fatalf("bitácora incompleta: %v", ev)
	}
}

func TestDosTerminalesMismaCara(t *testing.T) {
	if os.Getenv("CORTO") != "" {
		t.Skip()
	}
	addr := libre(t)
	arrancarSim(t, addr)
	s, _ := nuevoServicio(t, addr)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, ocupada := 0, 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.CrearVenta(Pedido{RequestID: "c" + string(rune('a'+i)), Cara: 3, Producto: 3, FormaPago: "efectivo", Monto: 20})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else if err == almacen.ErrCaraOcupada {
				ocupada++
			} else {
				t.Errorf("error inesperado: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if ok != 1 || ocupada != 7 {
		t.Fatalf("debía ganar exactamente una: ok=%d ocupada=%d", ok, ocupada)
	}
}

func TestSinFusionNoSeAceptanVentas(t *testing.T) {
	alm, _ := almacen.Abrir(filepath.Join(t.TempDir(), "pos.db"))
	defer alm.Cerrar()
	s := Nuevo(Config{DirFCC: "127.0.0.1:1", App: "POS1", WS: "POS01"}, alm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := s.CrearVenta(Pedido{RequestID: "x", Cara: 1, FormaPago: "efectivo", Monto: 10}); err != ErrFCCDesconectado {
		t.Fatalf("esperaba ErrFCCDesconectado, obtuvo %v", err)
	}
}

func TestValidaciones(t *testing.T) {
	alm, _ := almacen.Abrir(filepath.Join(t.TempDir(), "pos.db"))
	defer alm.Cerrar()
	s := Nuevo(Config{}, alm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := s.CrearVenta(Pedido{RequestID: "x", Cara: 1, FormaPago: "bitcoin", Monto: 10}); err != ErrFormaPago {
		t.Fatalf("forma de pago: %v", err)
	}
	if _, err := s.CrearVenta(Pedido{RequestID: "x", Cara: 1, FormaPago: "efectivo", Monto: -5}); err != ErrMonto {
		t.Fatalf("monto: %v", err)
	}
}

func nuevoServicioSinFusion(t *testing.T) (*Servicio, *almacen.Almacen) {
	alm, err := almacen.Abrir(filepath.Join(t.TempDir(), "pos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { alm.Cerrar() })
	return Nuevo(Config{DirFCC: "127.0.0.1:1", App: "POS1", WS: "POS01"}, alm, slog.New(slog.NewTextHandler(io.Discard, nil))), alm
}
