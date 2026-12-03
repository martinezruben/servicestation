package fdc

import "estacion/pos/internal/fcc"

// Adaptador expone un Cliente FDC como fcc.Conector: traduce los eventos XML a eventos neutrales.
type Adaptador struct {
	*Cliente
	eventos chan fcc.Evento
}

var _ fcc.Conector = (*Adaptador)(nil)

// Conectar abre la sesión FDC y la devuelve como fcc.Conector.
func ConectarFCC(addr, app, ws string) (fcc.Conector, error) {
	c, err := Conectar(addr, app, ws)
	if err != nil {
		return nil, err
	}
	a := &Adaptador{Cliente: c, eventos: make(chan fcc.Evento, 64)}
	go a.traducir()
	return a, nil
}

func (a *Adaptador) Notificar() <-chan fcc.Evento { return a.eventos }

func (a *Adaptador) traducir() {
	for {
		select {
		case <-a.Cerrado():
			return
		case ev := <-a.Cliente.Eventos:
			var out fcc.Evento
			switch ev.Tipo {
			case "FPStateChange":
				e, err := ParsearEstado(ev)
				if err != nil {
					continue
				}
				out.Estado = &e
			case "FuelSaleTrx":
				t, err := ParsearVenta(ev)
				if err != nil {
					continue
				}
				out.Venta = &t
			default:
				continue
			}
			select {
			case a.eventos <- out:
			case <-a.Cerrado():
				return
			}
		}
	}
}

// Cancelar: sin comando verificado para anular una autorización sin usar (pregunta 19 a Wayne).
func (a *Adaptador) Cancelar(int) error { return fcc.ErrNoImplementado }
