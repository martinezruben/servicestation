package router

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"estacion/pos/internal/fcc"
)

// Adaptador es el fcc.Conector del Router.
//
// VERIFICADO con la sonda en el Fusion de laboratorio (3 dic 2026), solo lectura:
//   - Precios  → REQ_FCRT_GRADES_CONFIG: GRADES=n, G00iGNR (producto), G00iL01 (precio nivel 1).
//   - Totales  → REQ_PUMP_GET_TOTALS_ID_00p: HOSES=k, H{h}TV (volumen), H{h}TM (monto).
//   - Estados y eventos → EVT_PUMP_STATUS_CHANGE_ID_00p con ST=... (solo se vio ERROR).
//
// NO IMPLEMENTADO (nombres y formatos sin verificar): autorizar, bloquear, limpiar, detalle de ventas,
// cancelar y cambiar precios (ErrNoImplementado). No usar este conector para vender todavía.
type Adaptador struct {
	*Cliente
	eventos chan fcc.Evento

	pmu    sync.Mutex // una petición a la vez
	wmu    sync.Mutex
	espera string       // RES_* esperado
	res    chan Mensaje // respuesta
	est    chan fcc.EstadoSurtidor
	nsurt  int
}

var _ fcc.Conector = (*Adaptador)(nil)

const esperaRespuesta = 5 * time.Second

func ConectarFCC(addr, _, _ string) (fcc.Conector, error) {
	c, err := Conectar(addr)
	if err != nil {
		return nil, err
	}
	if err := c.Suscribir("ALL"); err != nil {
		c.Cerrar()
		return nil, err
	}
	a := &Adaptador{Cliente: c, eventos: make(chan fcc.Evento, 64), res: make(chan Mensaje, 1)}
	go a.despachar()
	return a, nil
}

// despachar reparte lo que llega: respuestas a quien espera, estados de surtidor como eventos.
func (a *Adaptador) despachar() {
	for {
		select {
		case <-a.Cerrado():
			return
		case m := <-a.Mensajes:
			if e, ok := estadoDeEvento(m); ok {
				a.wmu.Lock()
				col := a.est
				a.wmu.Unlock()
				if col != nil {
					select {
					case col <- e:
					default:
					}
				}
				select {
				case a.eventos <- fcc.Evento{Estado: &e}:
				case <-a.Cerrado():
					return
				}
				continue
			}
			a.wmu.Lock()
			esperado := a.espera
			a.wmu.Unlock()
			if esperado != "" && m.Evento == esperado {
				select {
				case a.res <- m:
				default:
				}
			}
		}
	}
}

// estadoDeEvento traduce EVT_PUMP_STATUS_CHANGE_ID_00p. Solo ST=ERROR está verificado (→ FDC_ERRORSTATE);
// cualquier otro valor pasa como "ROUTER_<ST>" para no aparentar un estado FDC que no conocemos.
func estadoDeEvento(m Mensaje) (fcc.EstadoSurtidor, bool) {
	const pre = "EVT_PUMP_STATUS_CHANGE_ID_"
	if !strings.HasPrefix(m.Evento, pre) {
		return fcc.EstadoSurtidor{}, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(m.Evento, pre))
	if err != nil {
		return fcc.EstadoSurtidor{}, false
	}
	st := params(m)["ST"]
	return fcc.EstadoSurtidor{Dispositivo: n, Estado: normalizarEstado(st)}, true
}

func normalizarEstado(st string) string {
	if st == "ERROR" {
		return "FDC_ERRORSTATE"
	}
	return "ROUTER_" + st
}

// params convierte ["A=1","B=2"] en mapa (el valor puede tener '=' o estar vacío).
func params(m Mensaje) map[string]string {
	out := make(map[string]string, len(m.Params))
	for _, p := range m.Params {
		if k, v, ok := strings.Cut(p, "="); ok {
			out[k] = v
		}
	}
	return out
}

// peticion envía un REQ_* y espera su RES_* (mismo nombre con prefijo RES_).
func (a *Adaptador) peticion(req string, ps ...string) (map[string]string, error) {
	a.pmu.Lock()
	defer a.pmu.Unlock()
	a.wmu.Lock()
	a.espera = "RES_" + strings.TrimPrefix(req, "REQ_")
	a.wmu.Unlock()
	for len(a.res) > 0 {
		<-a.res
	}
	defer func() { a.wmu.Lock(); a.espera = ""; a.wmu.Unlock() }()
	if err := a.Enviar(Mensaje{Tipo: "POST", Evento: req, Params: ps}); err != nil {
		return nil, err
	}
	select {
	case m := <-a.res:
		return params(m), nil
	case <-time.After(esperaRespuesta):
		return nil, fcc.ErrTimeout
	case <-a.Cerrado():
		return nil, fcc.ErrSinConexion
	}
}

// surtidores devuelve cuántos hay (REQ_FCRT_PUMPS_CONFIG: PUMPS=n), con caché.
func (a *Adaptador) surtidores() (int, error) {
	a.wmu.Lock()
	n := a.nsurt
	a.wmu.Unlock()
	if n > 0 {
		return n, nil
	}
	p, err := a.peticion("REQ_FCRT_PUMPS_CONFIG", "PC=pos", "MID=1")
	if err != nil {
		return 0, err
	}
	n, err = strconv.Atoi(p["PUMPS"])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("router: PUMPS inválido %q", p["PUMPS"])
	}
	a.wmu.Lock()
	a.nsurt = n
	a.wmu.Unlock()
	return n, nil
}

func (a *Adaptador) Notificar() <-chan fcc.Evento { return a.eventos }

// Precios lee el precio de nivel 1 de cada producto (grado).
func (a *Adaptador) Precios() (map[int]float64, error) {
	p, err := a.peticion("REQ_FCRT_GRADES_CONFIG")
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(p["GRADES"])
	if err != nil || n <= 0 {
		return nil, fmt.Errorf("router: GRADES inválido %q", p["GRADES"])
	}
	out := map[int]float64{}
	for i := 1; i <= n; i++ {
		prod, e1 := strconv.Atoi(p[fmt.Sprintf("G%03dGNR", i)])
		precio, e2 := strconv.ParseFloat(p[fmt.Sprintf("G%03dL01", i)], 64)
		if e1 != nil || e2 != nil {
			return nil, fmt.Errorf("router: grado %d ilegible", i)
		}
		out[prod] = precio
	}
	return out, nil
}

// Totales lee los totalizadores de todas las mangueras de todos los surtidores.
func (a *Adaptador) Totales() ([]fcc.Totalizador, error) {
	ns, err := a.surtidores()
	if err != nil {
		return nil, err
	}
	var out []fcc.Totalizador
	for s := 1; s <= ns; s++ {
		p, err := a.peticion(fmt.Sprintf("REQ_PUMP_GET_TOTALS_ID_%03d", s))
		if err != nil {
			return nil, err
		}
		k, err := strconv.Atoi(p["HOSES"])
		if err != nil || k <= 0 {
			return nil, fmt.Errorf("router: HOSES inválido en surtidor %d", s)
		}
		for h := 1; h <= k; h++ {
			vol, e1 := strconv.ParseFloat(p[fmt.Sprintf("H%dTV", h)], 64)
			mon, e2 := strconv.ParseFloat(p[fmt.Sprintf("H%dTM", h)], 64)
			if e1 != nil || e2 != nil {
				return nil, fmt.Errorf("router: totales ilegibles surtidor %d manguera %d", s, h)
			}
			out = append(out, fcc.Totalizador{Dispositivo: s, Manguera: h, Volumen: vol, Monto: mon})
		}
	}
	return out, nil
}

// Estados pide el estado de todos los surtidores (REQ_PUMP_STATUS_ID_000): el Fusion contesta con un
// EVT_PUMP_STATUS_CHANGE por surtidor.
func (a *Adaptador) Estados() (map[int]string, error) {
	ns, err := a.surtidores()
	if err != nil {
		return nil, err
	}
	a.pmu.Lock()
	defer a.pmu.Unlock()
	col := make(chan fcc.EstadoSurtidor, 64)
	a.wmu.Lock()
	a.est = col
	a.wmu.Unlock()
	defer func() { a.wmu.Lock(); a.est = nil; a.wmu.Unlock() }()
	if err := a.Enviar(Mensaje{Tipo: "POST", Evento: "REQ_PUMP_STATUS_ID_000"}); err != nil {
		return nil, err
	}
	out := map[int]string{}
	limite := time.After(esperaRespuesta)
	for len(out) < ns {
		select {
		case e := <-col:
			out[e.Dispositivo] = e.Estado
		case <-limite:
			return nil, fcc.ErrTimeout
		case <-a.Cerrado():
			return nil, fcc.ErrSinConexion
		}
	}
	return out, nil
}

func (a *Adaptador) Autorizar(int, float64, string, bool, []int) error { return fcc.ErrNoImplementado }
func (a *Adaptador) Bloquear(int, int) error                           { return fcc.ErrNoImplementado }
func (a *Adaptador) Limpiar(int, int) error                            { return fcc.ErrNoImplementado }
func (a *Adaptador) Detalles() ([]fcc.VentaFCC, error)                 { return nil, fcc.ErrNoImplementado }
func (a *Adaptador) Cancelar(int) error                                { return fcc.ErrNoImplementado }
func (a *Adaptador) CambiarPrecios(map[int]float64) error              { return fcc.ErrNoImplementado }
