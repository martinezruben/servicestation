// Package servicio coordina ventas, almacén y Fusion. Es el único dueño del FCC.
package servicio

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"sync"
	"time"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/eventos"
	"estacion/pos/internal/fcc"
	"estacion/pos/internal/fdc"
	"estacion/pos/internal/venta"
)

var (
	ErrFCCDesconectado = errors.New("Fusion sin conexión: no se aceptan ventas nuevas")
	ErrFormaPago       = errors.New("forma de pago no válida")
	ErrMonto           = errors.New("monto no válido")
	ErrEstado          = errors.New("la venta no está en un estado que permita esta acción")
)

type Config struct {
	DirFCC string
	App    string
	WS     string
	// Productos que sirve cada manguera por surtidor se leen del Fusion; aquí solo tolerancia de lectura
	// Conectar abre la conexión con el Fusion; por defecto IFSF FDC.
	Conectar          fcc.Conectar
	ToleranciaVolumen float64
	// Órdenes de precio: cada cuánto mira el planificador (5 s), cuántos intentos antes de FALLIDA (5)
	// y la espera base entre intentos, que se duplica (10 s, tope 5 min).
	PlanificadorCada  time.Duration
	MaxIntentosPrecio int
	EsperaPrecio      time.Duration
	// cada cuánto se compara el estado local con el del Fusion (además de al conectar)
	IntervaloReconciliacion time.Duration
}

type Servicio struct {
	cfg   Config
	alm   *almacen.Almacen
	log   *slog.Logger
	mu    sync.RWMutex
	fcc   fcc.Conector
	recMu sync.Mutex
	bus   *eventos.Bus
}

func Nuevo(cfg Config, alm *almacen.Almacen, log *slog.Logger) *Servicio {
	if cfg.ToleranciaVolumen == 0 {
		cfg.ToleranciaVolumen = 0.01
	}
	if cfg.PlanificadorCada == 0 {
		cfg.PlanificadorCada = 5 * time.Second
	}
	if cfg.MaxIntentosPrecio == 0 {
		cfg.MaxIntentosPrecio = 5
	}
	if cfg.EsperaPrecio == 0 {
		cfg.EsperaPrecio = 10 * time.Second
	}
	if cfg.IntervaloReconciliacion == 0 {
		cfg.IntervaloReconciliacion = time.Minute
	}
	alm.Tolerancia = cfg.ToleranciaVolumen
	s := &Servicio{cfg: cfg, alm: alm, log: log, bus: eventos.Nuevo(1000)}
	var ultOrden sync.Map // id -> "estado|motivo": no repite un aviso idéntico
	alm.ObservarOrden(func(o *almacen.OrdenPrecio) {
		if prev, ok := ultOrden.Load(o.ID); ok && prev == o.Estado+"|"+o.Motivo {
			return
		}
		ultOrden.Store(o.ID, o.Estado+"|"+o.Motivo)
		s.bus.Publicar("precios.orden", "", OrdenEvento{o.ID, o.Estado, o.Motivo, o.AplicarEn})
	})
	alm.Observar(func(v *almacen.Venta) {
		s.bus.Publicar("venta.estado", v.Operador, VentaEvento{v.ID, v.Cara, string(v.Estado), v.FormaPago, v.Monto, v.Volumen, v.Precio})
	})
	return s
}

// VentaEvento es el cuerpo de `venta.estado`.
type VentaEvento struct {
	ID        string  `json:"id"`
	Cara      int     `json:"cara"`
	Estado    string  `json:"estado"`
	FormaPago string  `json:"forma_pago"`
	Monto     float64 `json:"monto"`
	Volumen   float64 `json:"volumen"`
	Precio    float64 `json:"precio"`
}

// Eventos es el bus de eventos para terminales y panel.
func (s *Servicio) Eventos() *eventos.Bus { return s.bus }

// Arrancar mantiene la conexión con el Fusion (con espera creciente) y procesa sus eventos.
func (s *Servicio) Arrancar(ctx context.Context) {
	go s.planificarPrecios(ctx)
	espera := time.Second
	for ctx.Err() == nil {
		c, err := s.conectar()(s.cfg.DirFCC, s.cfg.App, s.cfg.WS)
		if err != nil {
			s.log.Warn("no conecta con el Fusion", "err", err, "reintento", espera)
			select {
			case <-ctx.Done():
				return
			case <-time.After(espera):
			}
			if espera < 30*time.Second {
				espera *= 2
			}
			continue
		}
		espera = time.Second
		s.log.Info("conectado al Fusion")
		s.mu.Lock()
		s.fcc = c
		s.mu.Unlock()
		s.bus.Publicar("conexion.estado", "", map[string]bool{"fusion_conectado": true})
		s.leerPreciosFusion(c)
		s.reconciliar(c)
		s.procesar(ctx, c)
		s.mu.Lock()
		s.fcc = nil
		s.mu.Unlock()
		s.bus.Publicar("conexion.estado", "", map[string]bool{"fusion_conectado": false})
		c.Cerrar()
		s.log.Warn("conexión con el Fusion perdida")
	}
}

func (s *Servicio) conectar() fcc.Conectar {
	if s.cfg.Conectar != nil {
		return s.cfg.Conectar
	}
	return fdc.ConectarFCC
}

func (s *Servicio) procesar(ctx context.Context, c fcc.Conector) {
	t := time.NewTicker(s.cfg.IntervaloReconciliacion)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.leerPreciosFusion(c)
			s.reconciliar(c)
		case <-ctx.Done():
			return
		case <-c.Cerrado():
			return
		case ev := <-c.Notificar():
			s.evento(c, ev)
		}
	}
}

func (s *Servicio) Conectado() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.fcc != nil
}

func (s *Servicio) cliente() (fcc.Conector, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.fcc == nil {
		return nil, ErrFCCDesconectado
	}
	return s.fcc, nil
}

type Pedido struct {
	RequestID string
	Cara      int
	Producto  int
	FormaPago string
	Monto     float64
	Operador  string
	Terminal  string
	// ExigirTurno: la venta solo se permite con turno abierto y la cara asignada a él (la API lo activa).
	ExigirTurno bool
}

func nuevoID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// CrearVenta reserva la cara, la autoriza en el Fusion con el id de la venta como ReleaseToken.
func (s *Servicio) CrearVenta(p Pedido) (*almacen.Venta, error) {
	switch p.FormaPago {
	case "efectivo", "tarjeta", "credito", "flota":
	default:
		return nil, ErrFormaPago
	}
	if p.Monto <= 0 || p.Monto > 100000 || math.IsNaN(p.Monto) {
		return nil, ErrMonto
	}
	if p.RequestID == "" {
		return nil, errors.New("falta request_id")
	}
	// idempotencia: si ya existe, se devuelve tal cual aunque el Fusion esté caído
	if ex, err := s.alm.PorRequest(p.RequestID); err == nil {
		return ex, nil
	}
	if p.ExigirTurno {
		if err := s.alm.PuedeVender(p.Operador, p.Cara); err != nil {
			return nil, err
		}
	}
	c, err := s.cliente()
	if err != nil {
		return nil, err
	}
	id := nuevoID()
	v, existia, err := s.alm.Crear(&almacen.Venta{ID: id, RequestID: p.RequestID, Cara: p.Cara, Producto: p.Producto, FormaPago: p.FormaPago, MontoPedido: p.Monto, Token: id, Operador: p.Operador, Terminal: p.Terminal})
	if err != nil {
		return nil, err
	}
	if existia {
		return v, nil
	}
	if err := s.alm.Transicion(v.ID, venta.Autorizando, "", nil); err != nil {
		return nil, err
	}
	// lectura inicial: totalizador de volumen de cada manguera de la cara antes de autorizar
	if tots, err := c.Totales(); err == nil {
		m := map[int]float64{}
		for _, t := range tots {
			if t.Dispositivo == p.Cara {
				m[t.Manguera] = t.Volumen
			}
		}
		b, _ := json.Marshal(m)
		s.alm.Transicion(v.ID, venta.Autorizando, "lectura inicial", map[string]any{"snapshot": string(b)})
	}
	var prods []int
	if p.Producto != 0 {
		prods = []int{p.Producto}
	}
	if err := c.Autorizar(p.Cara, p.Monto, v.Token, true, prods); err != nil {
		var ef *fcc.ErrFCC
		if errors.As(err, &ef) || errors.Is(err, fcc.ErrSinConexion) {
			s.alm.Transicion(v.ID, venta.Fallida, err.Error(), nil)
			return s.alm.Obtener(v.ID)
		}
		// timeout: no se sabe si el Fusion autorizó; se deja AUTORIZANDO y la reconciliación decide
		s.log.Warn("autorización incierta", "venta", v.ID, "err", err)
		return s.alm.Obtener(v.ID)
	}
	if err := s.alm.Transicion(v.ID, venta.Autorizada, "", nil); err != nil {
		var et venta.ErrTransicion
		if !errors.As(err, &et) { // si los eventos ya la adelantaron, no es error
			return nil, err
		}
	}
	return s.alm.Obtener(v.ID)
}

func (s *Servicio) evento(c fcc.Conector, ev fcc.Evento) {
	switch {
	case ev.Estado != nil:
		e := ev.Estado
		s.bus.Publicar("cara.estado", "", map[string]any{"cara": e.Dispositivo, "estado": e.Estado})
		v, err := s.alm.ActivaDeCara(e.Dispositivo)
		if err != nil {
			return
		}
		switch e.Estado {
		case "FDC_STARTED":
			s.alm.Transicion(v.ID, venta.Abierta, "", nil)
		case "FDC_FUELLING":
			s.alm.Transicion(v.ID, venta.Despachando, "", nil)
		case "FDC_READY":
			if v.Estado == venta.Cancelando {
				// puede ser que terminó de despachar (llega su transacción) o que la autorización venció:
				// la reconciliación mira las transacciones antes de decidir
				s.reconciliar(c)
			}
		}
	case ev.Venta != nil:
		t := *ev.Venta
		if t.Estado != "Locked" && t.Estado != "Payable" {
			return
		}
		s.ventaTerminada(c, t)
	}
}

func (s *Servicio) ventaTerminada(c fcc.Conector, t fcc.VentaFCC) {
	v, err := s.alm.PorToken(t.Token)
	if err != nil {
		// venta del Fusion sin dueño en este sistema: se registra para revisión
		s.log.Warn("transacción huérfana", "cara", t.Dispositivo, "seq", t.Seq, "token", t.Token)
		s.alm.Huerfana(t.Dispositivo, t.Seq, t.Token, t.Monto, t.Volumen, t.Estado)
		return
	}
	if v.Estado == venta.Colgada || v.Estado == venta.Cobrando || v.Estado == venta.Cerrada {
		return // evento repetido
	}
	if v.Estado == venta.Cancelada || v.Estado == venta.Fallida {
		// combustible entregado de una venta que dimos por muerta: no se puede cobrar solo, se deja a revisión
		s.log.Error("transacción de una venta cancelada o fallida", "venta", v.ID, "estado", v.Estado, "cara", t.Dispositivo, "seq", t.Seq)
		s.alm.Huerfana(t.Dispositivo, t.Seq, t.Token, t.Monto, t.Volumen, t.Estado)
		return
	}
	campos := map[string]any{"fcc_seq": t.Seq, "manguera": t.Manguera, "monto": t.Monto, "volumen": t.Volumen, "precio": t.Precio}
	// lectura final y detección de anomalías contra el volumen vendido
	anom := ""
	var snap map[int]float64
	json.Unmarshal([]byte(v.Snapshot), &snap)
	ini, tieneIni := snap[t.Manguera]
	if tots, err := c.Totales(); err == nil {
		for _, tt := range tots {
			if tt.Dispositivo == t.Dispositivo && tt.Manguera == t.Manguera {
				campos["lectura_fin"] = tt.Volumen
				if tieneIni {
					campos["lectura_ini"] = ini
					if d := tt.Volumen - ini; math.Abs(d-t.Volumen) > s.cfg.ToleranciaVolumen {
						anom = fmt.Sprintf("lectura final-inicial=%.3f distinta del volumen vendido %.3f", d, t.Volumen)
					}
				}
			}
		}
	}
	if anom != "" {
		campos["anomalia"] = anom
		s.log.Warn("anomalía de lectura", "venta", v.ID, "detalle", anom)
	}
	if err := s.alm.Transicion(v.ID, venta.Colgada, "", campos); err != nil {
		s.log.Warn("no se pudo marcar colgada", "venta", v.ID, "err", err)
	}
}

// Cobrar registra el cobro y libera la transacción en el Fusion. El cobro con terminal bancario va en otra fase.
func (s *Servicio) Cobrar(id string) (*almacen.Venta, error) {
	v, err := s.alm.Obtener(id)
	if err != nil {
		return nil, err
	}
	if v.Estado == venta.Cerrada {
		return v, nil
	}
	if v.Estado != venta.Colgada && v.Estado != venta.Cobrando {
		return nil, ErrEstado
	}
	if err := s.alm.Transicion(id, venta.Cobrando, "", nil); err != nil {
		return nil, err
	}
	c, err := s.cliente()
	if err != nil {
		return nil, err // queda COBRANDO; se reintenta al reconectar
	}
	if err := c.Limpiar(v.Cara, v.FccSeq); err != nil {
		var ef *fcc.ErrFCC
		if errors.As(err, &ef) && ef.Codigo == "ERRCD_NOTRANS" {
			// ya estaba limpia en el Fusion: se considera cerrada
		} else {
			return nil, err
		}
	}
	if err := s.alm.Transicion(id, venta.Cerrada, "", nil); err != nil {
		return nil, err
	}
	return s.alm.Obtener(id)
}

func (s *Servicio) Obtener(id string) (*almacen.Venta, error) { return s.alm.Obtener(id) }

// Cancelar anula una venta que aún no despachó.
//   - CREADA: nunca llegó al Fusion; se cancela.
//   - AUTORIZADA: pasa a CANCELANDO y la cara sigue retenida. Se intenta anular la autorización en el Fusion;
//     mientras no haya comando verificado (pregunta 19) queda CANCELANDO hasta que el surtidor vuelva a
//     reposo sin transacción. Si el cliente despacha igual, la venta sigue su curso y se cobra.
//   - Ya cancelada o cancelándose: devuelve la venta tal cual (idempotente).
//   - Cualquier otro estado: ErrEstado.
func (s *Servicio) Cancelar(id string) (*almacen.Venta, error) {
	v, err := s.alm.Obtener(id)
	if err != nil {
		return nil, err
	}
	switch v.Estado {
	case venta.Cancelada, venta.Cancelando:
		return v, nil
	case venta.Creada:
		if err := s.alm.Transicion(id, venta.Cancelada, "cancelada por el operador antes de autorizar", nil); err != nil {
			return nil, err
		}
		return s.alm.Obtener(id)
	case venta.Autorizada:
	default:
		return nil, ErrEstado
	}
	if err := s.alm.Transicion(id, venta.Cancelando, "cancelación pedida por el operador", nil); err != nil {
		if errors.As(err, new(venta.ErrTransicion)) { // el surtidor abrió justo ahora
			return nil, ErrEstado
		}
		return nil, err
	}
	if c, err := s.cliente(); err == nil {
		switch err := c.Cancelar(v.Cara); {
		case err == nil:
			s.alm.Transicion(id, venta.Cancelada, "autorización anulada en el Fusion", nil)
		case errors.Is(err, fcc.ErrNoImplementado):
			s.log.Info("el Fusion no tiene comando de cancelación verificado: la cara queda retenida", "venta", id, "cara", v.Cara)
			s.reconciliar(c) // si el surtidor ya estaba en reposo, se resuelve ahora
		default:
			s.log.Warn("no se pudo anular la autorización en el Fusion", "venta", id, "err", err)
		}
	}
	return s.alm.Obtener(id)
}

func (s *Servicio) Listar(f almacen.Filtro) ([]*almacen.Venta, error) { return s.alm.Listar(f) }

func (s *Servicio) Precios() ([]almacen.Precio, error) { return s.alm.Precios() }

// Cara es un surtidor con su estado en el Fusion y si el POS puede venderle ahora.
type Cara struct {
	Cara       int    `json:"cara"`
	Estado     string `json:"estado"`  // vocabulario FDC
	Ocupada    bool   `json:"ocupada"` // el POS tiene una venta activa en la cara
	Disponible bool   `json:"disponible"`
}

// Caras lee el estado de los surtidores. Sin Fusion conectado devuelve ErrFCCDesconectado.
func (s *Servicio) Caras() ([]Cara, error) {
	c, err := s.cliente()
	if err != nil {
		return nil, err
	}
	est, err := c.Estados()
	if err != nil {
		return nil, err
	}
	out := make([]Cara, 0, len(est))
	for n, e := range est {
		_, errV := s.alm.ActivaDeCara(n)
		ocupada := errV == nil
		out = append(out, Cara{n, e, ocupada, !ocupada && (e == "FDC_READY" || e == "FDC_CALLING")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Cara < out[j].Cara })
	return out, nil
}

// reconciliar compara las transacciones y el estado de los surtidores del Fusion con las ventas locales.
// Se ejecuta al (re)conectar y cada cierto tiempo. Es idempotente.
func (s *Servicio) reconciliar(c fcc.Conector) {
	s.recMu.Lock()
	defer s.recMu.Unlock()
	trx, err := c.Detalles()
	if err != nil {
		s.log.Warn("reconciliación: no se pudo leer el Fusion", "err", err)
		return
	}
	estados, err := c.Estados()
	if err != nil {
		s.log.Warn("reconciliación: no se pudo leer el estado de surtidores", "err", err)
		return
	}
	enFusion := map[string]fcc.VentaFCC{}
	for _, t := range trx {
		enFusion[t.Token] = t
		v, err := s.alm.PorToken(t.Token)
		if err != nil {
			s.log.Warn("transacción sin dueño en el Fusion", "cara", t.Dispositivo, "seq", t.Seq, "token", t.Token)
			s.alm.Huerfana(t.Dispositivo, t.Seq, t.Token, t.Monto, t.Volumen, t.Estado)
			continue
		}
		switch v.Estado {
		case venta.Autorizando, venta.Autorizada, venta.Cancelando, venta.Abierta, venta.Despachando:
			// la venta terminó mientras no estábamos mirando; se toma el bloqueo para que nadie más la cobre
			s.ventaTerminada(c, t)
			if t.Estado == "Payable" {
				if err := c.Bloquear(t.Dispositivo, t.Seq); err != nil {
					s.log.Warn("no se pudo bloquear la venta recuperada", "venta", v.ID, "err", err)
				}
			}
		case venta.Colgada, venta.Cobrando:
			// debe seguir bloqueada por nosotros para que nadie más la tome
			if t.Estado == "Payable" {
				if err := c.Bloquear(t.Dispositivo, t.Seq); err != nil {
					s.log.Warn("no se pudo volver a bloquear", "venta", v.ID, "err", err)
				}
			}
		case venta.Cerrada:
			// cerrada localmente pero el Fusion aún la tiene: se limpia
			if err := c.Limpiar(t.Dispositivo, t.Seq); err != nil {
				s.log.Warn("no se pudo limpiar venta cerrada", "venta", v.ID, "err", err)
			}
		default:
			s.log.Warn("transacción del Fusion para una venta cancelada o fallida", "venta", v.ID, "estado", v.Estado)
			s.alm.Huerfana(t.Dispositivo, t.Seq, t.Token, t.Monto, t.Volumen, t.Estado)
		}
	}
	pend, err := s.alm.Pendientes()
	if err != nil {
		return
	}
	for _, v := range pend {
		if _, hay := enFusion[v.Token]; hay {
			continue
		}
		switch v.Estado {
		case venta.Autorizando, venta.Autorizada, venta.Cancelando, venta.Abierta, venta.Despachando:
			// sin transacción en el Fusion: el surtidor dice qué pasó
			e := estados[v.Cara]
			switch e {
			case "FDC_AUTHORISED":
				if v.Estado == venta.Autorizando {
					s.alm.Transicion(v.ID, venta.Autorizada, "recuperada tras respuesta perdida", nil)
				}
			case "FDC_STARTED":
				s.alm.Transicion(v.ID, venta.Abierta, "recuperada", nil)
			case "FDC_FUELLING":
				s.alm.Transicion(v.ID, venta.Despachando, "recuperada", nil)
			case "FDC_READY":
				// el surtidor está en reposo y no hay transacción: la autorización no existe o venció
				if v.Estado == venta.Autorizando {
					s.alm.Transicion(v.ID, venta.Fallida, "el Fusion no tiene la autorización", nil)
				} else {
					s.alm.Transicion(v.ID, venta.Cancelada, "surtidor en reposo sin transacción", nil)
				}
			}
		case venta.Cobrando:
			// el Fusion ya no la tiene: se terminó de limpiar antes de caer
			s.alm.Transicion(v.ID, venta.Cerrada, "ya no estaba en el Fusion", nil)
		case venta.Colgada:
			s.log.Error("venta cobrable que el Fusion ya no tiene", "venta", v.ID, "cara", v.Cara)
			s.alm.Transicion(v.ID, venta.Colgada, "ALERTA: el Fusion ya no tiene esta transacción", map[string]any{"anomalia": "el Fusion ya no tiene la transacción"})
		}
	}
	s.log.Info("reconciliación completa", "transacciones", len(trx), "pendientes", len(pend))
}

// TurnoActual es el turno abierto del operador (se abre con su primera venta).
func (s *Servicio) TurnoActual(operador string) (*almacen.Turno, error) {
	return s.alm.TurnoAbierto(operador)
}

// CerrarTurno cuadra el efectivo contado contra las ventas cobradas en efectivo y cierra el turno.
func (s *Servicio) CerrarTurno(operador string, efectivoContado float64) (*almacen.Turno, error) {
	return s.alm.CerrarTurno(operador, efectivoContado, s.lecturas())
}

func (s *Servicio) Turnos(operador string, limite int) ([]*almacen.Turno, error) {
	return s.alm.Turnos(operador, limite)
}

// lecturas lee los totalizadores del Fusion, sumando las mangueras de cada cara. Sin Fusion o con error devuelve
// nil: el turno sigue su curso y sus tramos quedan SIN_LECTURA (no se inventa un cuadre).
func (s *Servicio) lecturas() map[int]almacen.Lectura {
	c, err := s.cliente()
	if err != nil {
		return nil
	}
	tots, err := c.Totales()
	if err != nil {
		s.log.Warn("no se pudieron leer los totalizadores", "err", err)
		return nil
	}
	m := map[int]almacen.Lectura{}
	for _, t := range tots {
		l := m[t.Dispositivo]
		l.Volumen += t.Volumen
		l.Monto += t.Monto
		m[t.Dispositivo] = l
	}
	return m
}

// AbrirTurno abre el turno del operador con los surtidores que atiende y guarda su lectura inicial.
func (s *Servicio) AbrirTurno(operador, terminal string, caras []int) (*almacen.Turno, error) {
	return s.alm.AbrirTurno(operador, terminal, caras, s.lecturas())
}

// CambiarCaras cambia los surtidores del turno abierto: las que suelta cierran su tramo, las nuevas lo abren.
func (s *Servicio) CambiarCaras(operador string, caras []int) (*almacen.Turno, error) {
	return s.alm.CambiarCaras(operador, caras, s.lecturas())
}

func (s *Servicio) Turno(id string) (*almacen.Turno, error) { return s.alm.Turno(id) }

func (s *Servicio) Huerfanas(estado string, limite int) ([]*almacen.Huerfana, error) {
	return s.alm.HuerfanasLista(estado, limite)
}

// ResolverHuerfana la marca resuelta por el supervisor; desbloquea el cierre de turno de esa cara.
func (s *Servicio) ResolverHuerfana(id int64, motivo, nota, por string) error {
	return s.alm.ResolverHuerfana(id, motivo, nota, por)
}

// Totales lee los totalizadores de todas las mangueras del Fusion. Sin Fusion devuelve ErrFCCDesconectado.
func (s *Servicio) Totales() ([]fcc.Totalizador, error) {
	c, err := s.cliente()
	if err != nil {
		return nil, err
	}
	return c.Totales()
}
