// Package eventos es el bus de eventos del POS hacia terminales y panel.
// Cada evento lleva un número de secuencia; el bus recuerda los últimos N para que un cliente
// que se reconecta pida lo que se perdió. Si pide algo ya olvidado, se le avisa (perdido=true)
// y debe leer el estado actual por REST.
package eventos

import "sync"

type Evento struct {
	Seq  uint64 `json:"seq"`
	Tipo string `json:"tipo"`
	// Operador dueño del evento (ventas). Vacío = global. No se serializa.
	Operador string `json:"-"`
	Datos    any    `json:"datos"`
}

type Bus struct {
	mu   sync.Mutex
	seq  uint64
	hist []Evento // anillo: los últimos cap eventos en orden
	cap  int
	subs map[*Suscripcion]struct{}
}

// Suscripcion recibe eventos en C. Si el consumidor es demasiado lento, el bus la cierra
// (C se cierra); el cliente debe reconectar con su último seq.
type Suscripcion struct {
	C   chan Evento
	bus *Bus
}

func Nuevo(capacidad int) *Bus {
	return &Bus{cap: capacidad, subs: map[*Suscripcion]struct{}{}}
}

func (b *Bus) Publicar(tipo, operador string, datos any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	e := Evento{Seq: b.seq, Tipo: tipo, Operador: operador, Datos: datos}
	if len(b.hist) == b.cap {
		copy(b.hist, b.hist[1:])
		b.hist = b.hist[:b.cap-1]
	}
	b.hist = append(b.hist, e)
	for s := range b.subs {
		select {
		case s.C <- e:
		default: // consumidor lento: se corta, reconecta con su seq
			delete(b.subs, s)
			close(s.C)
		}
	}
}

// Ultimo es el seq más reciente (0 si no hubo eventos).
func (b *Bus) Ultimo() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

// Suscribir registra una suscripción y devuelve los eventos con seq > desde que aún se recuerdan.
// perdido=true si desde es anterior a lo que el bus recuerda (hay eventos que ya no existen).
// Con desde=0 no se reenvía historia: se empieza desde ahora.
func (b *Bus) Suscribir(desde uint64) (s *Suscripcion, atrasados []Evento, perdido bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s = &Suscripcion{C: make(chan Evento, 256), bus: b}
	b.subs[s] = struct{}{}
	if desde == 0 || desde >= b.seq {
		return s, nil, false
	}
	for _, e := range b.hist {
		if e.Seq > desde {
			atrasados = append(atrasados, e)
		}
	}
	if len(b.hist) > 0 && b.hist[0].Seq > desde+1 {
		perdido = true
	}
	return s, atrasados, perdido
}

func (s *Suscripcion) Cerrar() {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	if _, ok := s.bus.subs[s]; ok {
		delete(s.bus.subs, s)
		close(s.C)
	}
}
