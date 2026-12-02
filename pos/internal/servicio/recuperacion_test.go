package servicio

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/fdc"
	"estacion/pos/internal/venta"
)

func servicioEn(t *testing.T, addr, db string) (*Servicio, *almacen.Almacen, context.CancelFunc) {
	alm, err := almacen.Abrir(db)
	if err != nil {
		t.Fatal(err)
	}
	s := Nuevo(Config{DirFCC: addr, App: "POS1", WS: "POS01", IntervaloReconciliacion: time.Hour}, alm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	go s.Arrancar(ctx)
	for i := 0; i < 100 && !s.Conectado(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !s.Conectado() {
		cancel()
		t.Fatal("no conectó")
	}
	return s, alm, cancel
}

// El POS se cae con la venta en curso; el surtidor termina; al volver, el POS la recupera con sus lecturas.
func TestRecuperaVentaTrasCaidaDelPOS(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	db := filepath.Join(t.TempDir(), "pos.db")

	s1, alm1, parar1 := servicioEn(t, addr, db)
	v, err := s1.CrearVenta(Pedido{RequestID: "rc1", Cara: 1, Producto: 3, FormaPago: "efectivo", Monto: 40})
	if err != nil {
		t.Fatal(err)
	}
	// se cae el POS antes de que termine el despacho
	parar1()
	time.Sleep(200 * time.Millisecond)
	alm1.Cerrar()
	time.Sleep(4 * time.Second) // el surtidor termina sin POS conectado

	s2, alm2, parar2 := servicioEn(t, addr, db)
	defer parar2()
	defer alm2.Cerrar()
	c := esperar(t, s2, v.ID, venta.Colgada)
	if c.Monto != 40 || c.Volumen != 8 {
		t.Fatalf("datos recuperados: %+v", c)
	}
	if c.LecturaFin-c.LecturaIni < 7.99 || c.LecturaFin-c.LecturaIni > 8.01 || c.Anomalia != "" {
		t.Fatalf("lecturas recuperadas: ini=%v fin=%v anomalia=%q", c.LecturaIni, c.LecturaFin, c.Anomalia)
	}
	// la venta recuperada debe quedar bloqueada por este POS en el Fusion
	otro, err := fdc.Conectar(addr, "POS9", "W9")
	if err != nil {
		t.Fatal(err)
	}
	defer otro.Cerrar()
	det, err := otro.Detalles()
	if err != nil || len(det) != 1 || det[0].Estado != "Locked" || det[0].BloqueadaPor != "POS1" {
		t.Fatalf("la venta debía estar bloqueada por POS1: %+v %v", det, err)
	}
	if err := otro.Limpiar(det[0].Dispositivo, det[0].Seq); err == nil {
		t.Fatal("otro cliente no debía poder limpiar una venta bloqueada")
	}
	k, err := s2.Cobrar(v.ID)
	if err != nil || k.Estado != venta.Cerrada {
		t.Fatalf("cobro tras recuperación: %v %v", k, err)
	}
}

// Una transacción con token desconocido (otra aplicación) se registra como huérfana y no se toca.
func TestTransaccionHuerfana(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, alm := nuevoServicio(t, addr)
	otro, err := fdc.Conectar(addr, "POS9", "W9")
	if err != nil {
		t.Fatal(err)
	}
	defer otro.Cerrar()
	if err := otro.Autorizar(4, 30, "AJENO-1", false, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && alm.Huerfanas() == 0; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if alm.Huerfanas() != 1 {
		t.Fatalf("esperaba 1 huérfana, hay %d", alm.Huerfanas())
	}
	_ = s
}

// Autorización con respuesta perdida: la venta quedó AUTORIZANDO pero el Fusion no la tiene.
func TestAutorizacionPerdidaSeResuelve(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	db := filepath.Join(t.TempDir(), "pos.db")
	alm, err := almacen.Abrir(db)
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := alm.Crear(&almacen.Venta{ID: "v-perdida", RequestID: "rp", Cara: 2, Producto: 3, FormaPago: "efectivo", MontoPedido: 10, Token: "v-perdida"})
	if err != nil {
		t.Fatal(err)
	}
	alm.Transicion(v.ID, venta.Autorizando, "", nil)
	alm.Cerrar()
	s, alm2, parar := servicioEn(t, addr, db)
	defer parar()
	defer alm2.Cerrar()
	f := esperar(t, s, "v-perdida", venta.Fallida)
	if f.Estado != venta.Fallida {
		t.Fatal("debía quedar fallida")
	}
	// y la cara queda libre
	if _, err := s.CrearVenta(Pedido{RequestID: "nuevo", Cara: 2, Producto: 3, FormaPago: "efectivo", Monto: 10}); err != nil {
		t.Fatalf("cara debía estar libre: %v", err)
	}
}

// Cobro interrumpido: quedó COBRANDO y el Fusion aún tiene la venta; al volver se completa.
func TestCobroInterrumpidoSeCompleta(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	db := filepath.Join(t.TempDir(), "pos.db")
	s1, alm1, parar1 := servicioEn(t, addr, db)
	v, err := s1.CrearVenta(Pedido{RequestID: "ci1", Cara: 3, Producto: 3, FormaPago: "efectivo", Monto: 25})
	if err != nil {
		t.Fatal(err)
	}
	esperar(t, s1, v.ID, venta.Colgada)
	// el cobro empieza y el POS cae antes de limpiar en el Fusion
	if err := alm1.Transicion(v.ID, venta.Cobrando, "simulado", nil); err != nil {
		t.Fatal(err)
	}
	parar1()
	time.Sleep(200 * time.Millisecond)
	alm1.Cerrar()
	s2, alm2, parar2 := servicioEn(t, addr, db)
	defer parar2()
	defer alm2.Cerrar()
	// al volver, la venta sigue COBRANDO y bloqueada; el operador/terminal repite el cobro
	cur, _ := s2.Obtener(v.ID)
	if cur.Estado != venta.Cobrando {
		t.Fatalf("estado tras recuperación: %s", cur.Estado)
	}
	k, err := s2.Cobrar(v.ID)
	if err != nil || k.Estado != venta.Cerrada {
		t.Fatalf("cobro reintentado: %v %v", k, err)
	}
}
