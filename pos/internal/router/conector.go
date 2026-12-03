package router

import "estacion/pos/internal/fcc"

// Adaptador es el fcc.Conector del Router. HOY ES DE SOLO CONEXIÓN: conecta, se suscribe y mantiene
// viva la sesión, pero no autoriza ni lee ventas, porque los formatos de esas órdenes y de las
// respuestas no están verificados (ver PREGUNTAS_WAYNE.md y herramientas/sonda). No usar para vender.
type Adaptador struct {
	*Cliente
	eventos chan fcc.Evento
}

var _ fcc.Conector = (*Adaptador)(nil)

func ConectarFCC(addr, _, _ string) (fcc.Conector, error) {
	c, err := Conectar(addr)
	if err != nil {
		return nil, err
	}
	if err := c.Suscribir("ALL"); err != nil {
		c.Cerrar()
		return nil, err
	}
	a := &Adaptador{Cliente: c, eventos: make(chan fcc.Evento)}
	go func() { // por ahora se descartan los mensajes; falta traducirlos a fcc.Evento
		for {
			select {
			case <-c.Mensajes:
			case <-c.Cerrado():
				return
			}
		}
	}()
	return a, nil
}

func (a *Adaptador) Notificar() <-chan fcc.Evento { return a.eventos }

func (a *Adaptador) Autorizar(int, float64, string, bool, []int) error { return fcc.ErrNoImplementado }
func (a *Adaptador) Bloquear(int, int) error                           { return fcc.ErrNoImplementado }
func (a *Adaptador) Limpiar(int, int) error                            { return fcc.ErrNoImplementado }
func (a *Adaptador) Totales() ([]fcc.Totalizador, error)               { return nil, fcc.ErrNoImplementado }
func (a *Adaptador) Detalles() ([]fcc.VentaFCC, error)                 { return nil, fcc.ErrNoImplementado }
func (a *Adaptador) Estados() (map[int]string, error)                  { return nil, fcc.ErrNoImplementado }
func (a *Adaptador) Cancelar(int) error                                { return fcc.ErrNoImplementado }
func (a *Adaptador) CambiarPrecios(map[int]float64) error              { return fcc.ErrNoImplementado }
func (a *Adaptador) Precios() (map[int]float64, error)                 { return nil, fcc.ErrNoImplementado }
