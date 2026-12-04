package servicio

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/fcc"
	"estacion/pos/internal/venta"
)

// servicio rápido (planificador cada 50 ms) contra el simulador o un conector falso
func servicioConCfg(t *testing.T, cfg Config) (*Servicio, *almacen.Almacen) {
	t.Helper()
	alm, err := almacen.Abrir(filepath.Join(t.TempDir(), "pos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { alm.Cerrar() })
	if cfg.PlanificadorCada == 0 {
		cfg.PlanificadorCada = 50 * time.Millisecond
	}
	cfg.App, cfg.WS = "POS1", "POS01"
	s := Nuevo(cfg, alm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return s, alm
}

func arrancar(t *testing.T, s *Servicio) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Arrancar(ctx)
	for i := 0; i < 100 && !s.Conectado(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !s.Conectado() {
		t.Fatal("no conectó")
	}
}

func esperarOrden(t *testing.T, s *Servicio, id, estado string) *almacen.OrdenPrecio {
	t.Helper()
	var o *almacen.OrdenPrecio
	for i := 0; i < 200; i++ {
		o, _ = s.Orden(id)
		if o != nil && o.Estado == estado {
			return o
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("la orden %s no llegó a %s: %+v", id, estado, o)
	return nil
}

func items(prod int, precio float64) []almacen.ItemPrecio {
	return []almacen.ItemPrecio{{Producto: prod, Nombre: "Gasolina Premium", Precio: precio}}
}

func TestOrdenInmediataSeAplicaYConfirma(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, _ := servicioConCfg(t, Config{DirFCC: addr})
	sub, _, _ := s.Eventos().Suscribir(0)
	defer sub.Cerrar()
	arrancar(t, s)

	if _, existia, err := s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 295.5), Origen: "host", Por: "host1"}); err != nil || existia {
		t.Fatal(existia, err)
	}
	o := esperarOrden(t, s, "o1", almacen.OrdAplicada)
	if o.Antes[3] != 5 || o.Despues[3] != 295.5 || o.Intentos != 1 || o.Enviada == nil || o.Aplicada == nil {
		t.Fatalf("auditoría incompleta: %+v", o)
	}
	ps, _ := s.Precios()
	if p := precioDe(ps, 3); p == nil || p.Precio != 295.5 || p.Nombre != "Gasolina Premium" || p.Por != "host1" {
		t.Fatalf("la lista debía cambiar al confirmar: %+v", ps)
	}
	if p := precioDe(ps, 6); p == nil || p.Precio != 5 || p.Por != "fusion" {
		t.Fatalf("los demás productos siguen como los leyó el Fusion: %+v", ps)
	}
	// el surtidor cobra el precio nuevo de punta a punta
	v, err := s.CrearVenta(Pedido{RequestID: "r1", Cara: 1, Producto: 3, FormaPago: "efectivo", Monto: 295.5, Operador: "u"})
	if err != nil {
		t.Fatal(err)
	}
	if got := esperar(t, s, v.ID, venta.Colgada); got.Precio != 295.5 || got.Volumen != 1 {
		t.Fatalf("la venta debía usar el precio nuevo: %+v", got)
	}
	// eventos: la orden pasó por ENVIANDO y APLICADA, y se avisó la lista
	var estados []string
	var lista bool
	for len(sub.C) > 0 {
		e := <-sub.C
		switch e.Tipo {
		case "precios.orden":
			estados = append(estados, e.Datos.(OrdenEvento).Estado)
		case "precios.actualizados":
			lista = true
		}
	}
	if len(estados) < 2 || estados[len(estados)-1] != "APLICADA" || !lista {
		t.Fatalf("eventos: %v lista=%v", estados, lista)
	}
}

func TestOrdenProgramadaEsperaSuHora(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, _ := servicioConCfg(t, Config{DirFCC: addr})
	arrancar(t, s)
	hora := time.Now().Add(1500 * time.Millisecond)
	s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 300), AplicarEn: &hora, Origen: "host"})
	esperarOrden(t, s, "o1", almacen.OrdProgramada)
	time.Sleep(600 * time.Millisecond)
	if o, _ := s.Orden("o1"); o.Estado != almacen.OrdProgramada {
		t.Fatalf("no debía aplicarse antes de su hora: %s", o.Estado)
	}
	if ps, _ := s.Precios(); !sinCambios(ps, 3) {
		t.Fatalf("la lista no debe cambiar antes: %+v", ps)
	}
	o := esperarOrden(t, s, "o1", almacen.OrdAplicada)
	if o.Aplicada.Before(hora) {
		t.Fatalf("se aplicó %v antes de su hora %v", o.Aplicada, hora)
	}
	if o.AtrasoSeg != 0 {
		t.Fatalf("a tiempo no hay atraso: %d", o.AtrasoSeg)
	}
}

func TestOrdenConHoraVencidaSeAplicaYMarcaElAtraso(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, _ := servicioConCfg(t, Config{DirFCC: addr})
	arrancar(t, s)
	hace := time.Now().Add(-time.Hour)
	s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 300), AplicarEn: &hace, Origen: "host"})
	o := esperarOrden(t, s, "o1", almacen.OrdAplicada)
	if o.AtrasoSeg < 3590 {
		t.Fatalf("debía marcar ~1 h de atraso: %d", o.AtrasoSeg)
	}
}

func TestOrdenesSeAplicanEnOrdenDeHoraNoDeLlegada(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, _ := servicioConCfg(t, Config{DirFCC: addr})
	arrancar(t, s)
	h1, h2 := time.Now().Add(800*time.Millisecond), time.Now().Add(1600*time.Millisecond)
	s.RecibirOrden(PedidoOrden{ID: "tarde", Items: items(3, 200), AplicarEn: &h2, Origen: "host"}) // llega primero
	s.RecibirOrden(PedidoOrden{ID: "temprano", Items: items(3, 100), AplicarEn: &h1, Origen: "host"})
	a := esperarOrden(t, s, "temprano", almacen.OrdAplicada)
	b := esperarOrden(t, s, "tarde", almacen.OrdAplicada)
	if !a.Aplicada.Before(*b.Aplicada) {
		t.Fatalf("temprano %v debía ir antes que tarde %v", a.Aplicada, b.Aplicada)
	}
	if ps, _ := s.Precios(); ps[0].Precio != 200 {
		t.Fatalf("el precio final debía ser el de la última hora: %+v", ps)
	}
}

func TestOrdenIdempotentePorId(t *testing.T) {
	s, _ := nuevoServicioSinFusion(t)
	a, existia, err := s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 300), Origen: "host"})
	if err != nil || existia {
		t.Fatal(existia, err)
	}
	b, existia, err := s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 999), Origen: "host"}) // reintento del host
	if err != nil || !existia || b.Items[0].Precio != 300 || !b.Recibida.Equal(a.Recibida) {
		t.Fatalf("debía devolver la original: %+v existia=%v err=%v", b, existia, err)
	}
	if l, _ := s.Ordenes("", 0); len(l) != 1 {
		t.Fatalf("no debía duplicar: %d", len(l))
	}
}

func TestCancelarOrden(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, _ := servicioConCfg(t, Config{DirFCC: addr})
	arrancar(t, s)
	hora := time.Now().Add(time.Hour)
	s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 300), AplicarEn: &hora, Origen: "host"})
	esperarOrden(t, s, "o1", almacen.OrdProgramada)
	if o, err := s.CancelarOrden("o1"); err != nil || o.Estado != almacen.OrdCancelada {
		t.Fatalf("%+v %v", o, err)
	}
	if o, err := s.CancelarOrden("o1"); err != nil || o.Estado != almacen.OrdCancelada {
		t.Fatalf("idempotente: %+v %v", o, err)
	}
	// una ya aplicada no se cancela
	s.RecibirOrden(PedidoOrden{ID: "o2", Items: items(3, 300), Origen: "host"})
	esperarOrden(t, s, "o2", almacen.OrdAplicada)
	if _, err := s.CancelarOrden("o2"); !errors.Is(err, ErrOrdenEstado) {
		t.Fatalf("esperaba ErrOrdenEstado: %v", err)
	}
	if _, err := s.CancelarOrden("nada"); !errors.Is(err, almacen.ErrNoExiste) {
		t.Fatalf("%v", err)
	}
}

func TestOrdenSinFusionEsperaYNoCuentaIntentos(t *testing.T) {
	s, _ := nuevoServicioSinFusion(t)
	s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 300), Origen: "host"})
	s.procesarOrdenes(time.Now())
	s.procesarOrdenes(time.Now())
	o, _ := s.Orden("o1")
	if o.Estado != almacen.OrdRecibida || o.Intentos != 0 || o.Motivo == "" {
		t.Fatalf("debía esperar la conexión sin gastar intentos: %+v", o)
	}
}

func TestOrdenEnviandoSeRetomaTrasReinicio(t *testing.T) {
	addr := libre(t)
	arrancarSim(t, addr)
	s, alm := servicioConCfg(t, Config{DirFCC: addr})
	s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 300), Origen: "host"})
	// el POS cayó a mitad del envío
	if err := alm.ActualizarOrden("o1", []string{almacen.OrdRecibida}, almacen.OrdEnviando, map[string]any{"intentos": 1}); err != nil {
		t.Fatal(err)
	}
	arrancar(t, s)
	if o := esperarOrden(t, s, "o1", almacen.OrdAplicada); o.Intentos != 2 {
		t.Fatalf("%+v", o)
	}
}

func TestValidacionDeOrdenes(t *testing.T) {
	s, _ := nuevoServicioSinFusion(t)
	lejos := time.Now().Add(3 * 365 * 24 * time.Hour)
	casos := map[string]PedidoOrden{
		"sin id":            {Items: items(3, 1), Origen: "host"},
		"sin items":         {ID: "a", Origen: "host"},
		"producto 0":        {ID: "a", Items: items(0, 1), Origen: "host"},
		"precio 0":          {ID: "a", Items: items(3, 0), Origen: "host"},
		"precio negativo":   {ID: "a", Items: items(3, -2), Origen: "host"},
		"producto repetido": {ID: "a", Items: append(items(3, 1), items(3, 2)...), Origen: "host"},
		"muy lejos":         {ID: "a", Items: items(3, 1), AplicarEn: &lejos, Origen: "host"},
	}
	for nombre, p := range casos {
		if _, _, err := s.RecibirOrden(p); !errors.Is(err, ErrOrden) {
			t.Errorf("%s debía ser inválida: %v", nombre, err)
		}
	}
	if o, _, err := s.RecibirOrden(PedidoOrden{Items: items(3, 1), Origen: "local"}); err != nil || o.ID == "" {
		t.Errorf("la local recibe id del POS: %+v %v", o, err)
	}
}

// --- con conector falso: fallos que el simulador no produce ---

type falso struct {
	fcc.Conector // lo que no se usa en estas pruebas
	precios      map[int]float64
	cambiar      func(map[int]float64) error // nil = aplica bien
	ev           chan fcc.Evento
	cerr         chan struct{}
}

func nuevoFalso() *falso {
	return &falso{precios: map[int]float64{3: 5}, ev: make(chan fcc.Evento), cerr: make(chan struct{})}
}
func (f *falso) Precios() (map[int]float64, error) {
	out := map[int]float64{}
	for k, v := range f.precios {
		out[k] = v
	}
	return out, nil
}
func (f *falso) CambiarPrecios(p map[int]float64) error {
	if f.cambiar != nil {
		return f.cambiar(p)
	}
	for k, v := range p {
		f.precios[k] = v
	}
	return nil
}
func (f *falso) Notificar() <-chan fcc.Evento        { return f.ev }
func (f *falso) Cerrado() <-chan struct{}            { return f.cerr }
func (f *falso) Cerrar()                             {}
func (f *falso) Detalles() ([]fcc.VentaFCC, error)   { return nil, nil }
func (f *falso) Estados() (map[int]string, error)    { return map[int]string{}, nil }
func (f *falso) Totales() ([]fcc.Totalizador, error) { return nil, nil }

func servicioFalso(t *testing.T, f *falso, cfg Config) (*Servicio, *almacen.Almacen) {
	cfg.PlanificadorCada = time.Hour // el test avanza el planificador a mano
	cfg.Conectar = func(string, string, string) (fcc.Conector, error) { return f, nil }
	s, alm := servicioConCfg(t, cfg)
	cfg.PlanificadorCada = time.Hour
	arrancar(t, s)
	return s, alm
}

func TestFusionRechazaProductoDesconocidoFallaDeInmediato(t *testing.T) {
	f := nuevoFalso()
	f.cambiar = func(map[int]float64) error { return &fcc.ErrFCC{Codigo: "ERRCD_BADPROD"} }
	s, _ := servicioFalso(t, f, Config{MaxIntentosPrecio: 5})
	s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(99, 300), Origen: "host"})
	s.procesarOrdenes(time.Now())
	o, _ := s.Orden("o1")
	if o.Estado != almacen.OrdFallida || o.Intentos != 1 || o.Motivo == "" {
		t.Fatalf("BADPROD es permanente: %+v", o)
	}
	if ps, _ := s.Precios(); !sinCambios(ps, 3) {
		t.Fatalf("la lista no debe cambiar: %+v", ps)
	}
}

func TestSinConfirmacionReintentaYFallaAlAgotar(t *testing.T) {
	f := nuevoFalso()
	f.cambiar = func(map[int]float64) error { return nil } // dice OK pero no cambia nada
	s, _ := servicioFalso(t, f, Config{MaxIntentosPrecio: 3, EsperaPrecio: time.Millisecond})
	s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 300), Origen: "host"})
	ahora := time.Now().Add(time.Hour)
	for i := 0; i < 5; i++ {
		s.procesarOrdenes(ahora.Add(time.Duration(i) * time.Hour))
	}
	o, _ := s.Orden("o1")
	if o.Estado != almacen.OrdFallida || o.Intentos != 3 {
		t.Fatalf("debía agotar 3 intentos: %+v", o)
	}
	if ps, _ := s.Precios(); !sinCambios(ps, 3) {
		t.Fatalf("nunca se da por aplicada sin verificar: %+v", ps)
	}
}

func TestReintentoDetieneALasSiguientes(t *testing.T) {
	f := nuevoFalso()
	falla := true
	f.cambiar = func(p map[int]float64) error {
		if falla {
			return errors.New("timeout")
		}
		for k, v := range p {
			f.precios[k] = v
		}
		return nil
	}
	s, _ := servicioFalso(t, f, Config{MaxIntentosPrecio: 5, EsperaPrecio: time.Hour})
	h1, h2 := time.Now().Add(-2*time.Minute), time.Now().Add(-time.Minute)
	s.RecibirOrden(PedidoOrden{ID: "a", Items: items(3, 100), AplicarEn: &h1, Origen: "host"})
	s.RecibirOrden(PedidoOrden{ID: "b", Items: items(3, 200), AplicarEn: &h2, Origen: "host"})
	s.procesarOrdenes(time.Now())
	if o, _ := s.Orden("a"); o.Estado != almacen.OrdEnviando || o.Intentos != 1 {
		t.Fatalf("a debía quedar en reintento: %+v", o)
	}
	if o, _ := s.Orden("b"); o.Estado == almacen.OrdAplicada || o.Intentos != 0 {
		t.Fatalf("b no debe saltarse a a (mismo producto): %+v", o)
	}
	falla = false
	s.procesarOrdenes(time.Now().Add(2 * time.Hour)) // pasó la espera
	for _, id := range []string{"a", "b"} {
		if o, _ := s.Orden(id); o.Estado != almacen.OrdAplicada {
			t.Fatalf("%s: %+v", id, o)
		}
	}
	if f.precios[3] != 200 {
		t.Fatalf("debía terminar en 200: %v", f.precios)
	}
}

func TestProtocoloSinCambioDePrecioFallaDeInmediato(t *testing.T) {
	f := nuevoFalso()
	f.cambiar = func(map[int]float64) error { return fcc.ErrNoImplementado }
	s, _ := servicioFalso(t, f, Config{})
	s.RecibirOrden(PedidoOrden{ID: "o1", Items: items(3, 300), Origen: "host"})
	s.procesarOrdenes(time.Now())
	if o, _ := s.Orden("o1"); o.Estado != almacen.OrdFallida || o.Intentos != 1 {
		t.Fatalf("%+v", o)
	}
}

func precioDe(ps []almacen.Precio, prod int) *almacen.Precio {
	for i := range ps {
		if ps[i].Producto == prod {
			return &ps[i]
		}
	}
	return nil
}

// la lista sigue como la leyó el Fusion (5 y por "fusion"): ninguna orden la tocó
func sinCambios(ps []almacen.Precio, prod int) bool {
	p := precioDe(ps, prod)
	return p != nil && p.Precio == 5 && p.Por == "fusion"
}

func TestLeePreciosYProductosDelFusionAlConectar(t *testing.T) {
	f := nuevoFalso()
	f.precios = map[int]float64{3: 295.5, 6: 250, 8: 210}
	s, _ := servicioFalso(t, f, Config{})
	var ps []almacen.Precio
	for i := 0; i < 50 && len(ps) != 3; i++ {
		ps, _ = s.Precios()
		time.Sleep(100 * time.Millisecond)
	}
	if len(ps) != 3 || ps[0].Producto != 3 || ps[0].Precio != 295.5 || ps[0].Nombre != "Producto 3" || ps[0].Por != "fusion" {
		t.Fatalf("al conectar debe leer producto y precio del Fusion: %+v", ps)
	}
}

func TestPrecioCambiadoEnElFusionLlegaAlPOSYConservaElNombre(t *testing.T) {
	f := nuevoFalso()
	s, _ := servicioFalso(t, f, Config{})
	for i := 0; i < 50 && precioDe(mustPrecios(s), 3) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if err := s.NombrarProducto(3, "Gasolina Premium"); err != nil {
		t.Fatal(err)
	}
	f.precios[3] = 301 // alguien lo cambió en el Fusion, fuera del POS
	s.leerPreciosFusion(f)
	if p := precioDe(mustPrecios(s), 3); p == nil || p.Precio != 301 || p.Nombre != "Gasolina Premium" || p.Por != "fusion" {
		t.Fatalf("debe reflejar el precio del Fusion y conservar el nombre: %+v", p)
	}
	// el Fusion deja de responder: la lista queda como estaba, no se borra ni se inventa nada
	g := &sinPrecios{Conector: f}
	s.leerPreciosFusion(g)
	if p := precioDe(mustPrecios(s), 3); p == nil || p.Precio != 301 {
		t.Fatalf("sin respuesta del Fusion la lista no cambia: %+v", p)
	}
}

type sinPrecios struct{ fcc.Conector }

func (sinPrecios) Precios() (map[int]float64, error) { return nil, errors.New("sin respuesta") }

func mustPrecios(s *Servicio) []almacen.Precio { ps, _ := s.Precios(); return ps }

func TestNombrarProducto(t *testing.T) {
	f := nuevoFalso()
	s, _ := servicioFalso(t, f, Config{})
	for i := 0; i < 50 && precioDe(mustPrecios(s), 3) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if err := s.NombrarProducto(3, "x"); !errors.Is(err, ErrNombreProducto) {
		t.Fatalf("nombre corto: %v", err)
	}
	if err := s.NombrarProducto(99, "Diesel"); !errors.Is(err, almacen.ErrNoExiste) {
		t.Fatalf("producto que el Fusion no tiene: %v", err)
	}
	if err := s.NombrarProducto(3, "Gasoil"); err != nil {
		t.Fatal(err)
	}
	if p := precioDe(mustPrecios(s), 3); p.Nombre != "Gasoil" || p.Precio != 5 {
		t.Fatalf("solo cambia el nombre: %+v", p)
	}
}

type conNombres struct {
	fcc.Conector
	n map[int]string
}

func (c conNombres) Nombres() (map[int]string, error) { return c.n, nil }

func TestNombreDelFusionReemplazaSoloElNombrePorDefecto(t *testing.T) {
	f := nuevoFalso()
	f.precios = map[int]float64{3: 295.5, 6: 250, 8: 210}
	s, _ := servicioFalso(t, f, Config{})
	for i := 0; i < 50 && precioDe(mustPrecios(s), 3) == nil; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	// el POS ya tiene "Producto 3" (no había nombres): al leerlos del Fusion se completa aunque el precio no cambie
	g := conNombres{Conector: f, n: map[int]string{3: "Gasolina Excellium", 6: "Gasolina Regular"}}
	s.leerPreciosFusion(g)
	if p := precioDe(mustPrecios(s), 3); p == nil || p.Nombre != "Gasolina Excellium" {
		t.Fatalf("debe tomar el nombre del Fusion: %+v", p)
	}
	// un nombre puesto a mano no se pisa
	if err := s.NombrarProducto(6, "Regular POS"); err != nil {
		t.Fatal(err)
	}
	s.leerPreciosFusion(g)
	if p := precioDe(mustPrecios(s), 6); p == nil || p.Nombre != "Regular POS" {
		t.Fatalf("no debe pisar el nombre puesto en el POS: %+v", p)
	}
	// producto sin nombre en el Fusion: queda "Producto N"
	if p := precioDe(mustPrecios(s), 8); p == nil || p.Nombre != "Producto 8" {
		t.Fatalf("sin nombre del Fusion queda el genérico: %+v", p)
	}
}
