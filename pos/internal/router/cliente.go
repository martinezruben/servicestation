package router

import (
	"bufio"
	"net"
	"sync"
	"time"

	"estacion/pos/internal/fcc"
)

// Cliente es el transporte TCP del Router: envía marcos, entrega los recibidos y mantiene viva la conexión.
type Cliente struct {
	conn     net.Conn
	wmu      sync.Mutex
	Mensajes chan Mensaje // todo lo que llega del Fusion (respuestas y eventos)
	cerrado  chan struct{}
	once     sync.Once
}

// Intervalo del mensaje de vida. El manual da ECHO cada 150 s (el Fusion cierra a los 360 s).
// SIN VERIFICAR: nombre exacto del mensaje de vida; se usa Tipo "ECHO". Confirmar con la sonda/Wayne.
const IntervaloEco = 100 * time.Second

func Conectar(addr string) (*Cliente, error) { return ConectarCon(addr, IntervaloEco) }

func ConectarCon(addr string, eco time.Duration) (*Cliente, error) {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	c := &Cliente{conn: conn, Mensajes: make(chan Mensaje, 256), cerrado: make(chan struct{})}
	go c.leer()
	go c.eco(eco)
	return c, nil
}

func (c *Cliente) Enviar(m Mensaje) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	select {
	case <-c.cerrado: // ya cerrado: no se escribe (una escritura tras el cierre del otro lado puede "tener éxito")
		return fcc.ErrSinConexion
	default:
	}
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.conn.Write(Codificar(m))
	if err != nil {
		c.Cerrar()
		return fcc.ErrSinConexion
	}
	return nil
}

// Suscribir pide los eventos que coinciden con el patrón (por ejemplo "ALL" o "EVT_PUMP_*").
func (c *Cliente) Suscribir(patron string) error {
	return c.Enviar(Mensaje{Tipo: "SUBSCRIBE", Evento: patron})
}

func (c *Cliente) leer() {
	defer c.Cerrar()
	r := bufio.NewReader(c.conn)
	for {
		m, err := Leer(r)
		if err != nil {
			return
		}
		select {
		case c.Mensajes <- m:
		case <-c.cerrado:
			return
		}
	}
}

func (c *Cliente) eco(cada time.Duration) {
	t := time.NewTicker(cada)
	defer t.Stop()
	for {
		select {
		case <-c.cerrado:
			return
		case <-t.C:
			if c.Enviar(Mensaje{Tipo: "ECHO"}) != nil {
				return
			}
		}
	}
}

func (c *Cliente) Cerrado() <-chan struct{} { return c.cerrado }

func (c *Cliente) Cerrar() {
	c.once.Do(func() {
		c.conn.Close() // primero la conexión, luego el aviso: quien despierta ya la ve cerrada
		close(c.cerrado)
	})
}
