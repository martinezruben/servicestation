// Package tg lee los tanques de la TG (Veeder-Root TLS) por TCP. Solo lectura, solo transporte y formato.
//
// SIN VERIFICAR contra un equipo real: el formato "computadora" del comando I20100 (inventario en tanque) sigue la
// documentación pública del TLS-350 tal como se recuerda; hay que probarlo con la TG de una estación (modelo y
// firmware por confirmar, docs/ARQUITECTURA_POS.md §17.7) y ajustar el parser. Si la TG no responde, el dato es
// "sin datos": nunca se inventa ni se arrastra un valor viejo.
package tg

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Umbrales de alerta (las unidades son las que configure la TG: galones y pulgadas en RD).
const (
	NivelBajoPct = 20.0
	AguaAlta     = 1.0
)

type Tanque struct {
	Numero      int      `json:"numero"`
	Producto    string   `json:"producto"` // código de producto de la TG
	Estado      string   `json:"estado,omitempty"`
	Volumen     float64  `json:"volumen"`
	VolumenTC   float64  `json:"volumen_tc"` // compensado por temperatura
	Vacio       float64  `json:"vacio"`      // ullage
	Altura      float64  `json:"altura"`
	Agua        float64  `json:"agua"`
	Temperatura float64  `json:"temperatura"`
	VolumenAgua float64  `json:"volumen_agua"`
	NivelPct    float64  `json:"nivel_pct"`
	Alertas     []string `json:"alertas,omitempty"` // BAJO, AGUA
}

func (t *Tanque) evaluar() {
	if cap := t.Volumen + t.Vacio; cap > 0 {
		t.NivelPct = math.Round(t.Volumen/cap*1000) / 10
		if t.NivelPct < NivelBajoPct {
			t.Alertas = append(t.Alertas, "BAJO")
		}
	}
	if t.Agua > AguaAlta {
		t.Alertas = append(t.Alertas, "AGUA")
	}
}

// Conector es lo único que el resto del POS sabe de la TG.
type Conector interface {
	Leer(ctx context.Context) ([]Tanque, error)
}

// Parsear interpreta la respuesta a I20100 en formato computadora:
//
//	SOH I20100 YYMMDDHHMM \n
//	TT P SSSS NN <NN campos de 8 hex IEEE-754> \n   (uno por tanque)
//	&& CCCC ETX
//
// Campos: volumen, volumen TC, vacío, altura, agua, temperatura, volumen de agua.
func Parsear(b []byte) ([]Tanque, error) {
	b = bytes.Trim(b, "\x01\x03\r\n ")
	if !bytes.HasPrefix(b, []byte("I20100")) {
		return nil, fmt.Errorf("tg: respuesta inesperada %q", abreviar(b))
	}
	var out []Tanque
	for i, l := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if i == 0 || l == "" {
			continue // cabecera con comando y fecha
		}
		if strings.HasPrefix(l, "&&") {
			break
		}
		if len(l) < 9 {
			return nil, fmt.Errorf("tg: registro corto %q", l)
		}
		num, err := strconv.Atoi(l[:2])
		if err != nil {
			return nil, fmt.Errorf("tg: número de tanque %q", l[:2])
		}
		n, err := strconv.Atoi(l[7:9])
		if err != nil || n < 0 || len(l) < 9+8*n {
			return nil, fmt.Errorf("tg: campos del tanque %d: %q", num, l)
		}
		f := make([]float64, 7)
		for k := 0; k < n && k < len(f); k++ {
			v, err := strconv.ParseUint(l[9+8*k:17+8*k], 16, 32)
			if err != nil {
				return nil, fmt.Errorf("tg: valor del tanque %d: %w", num, err)
			}
			x := float64(math.Float32frombits(uint32(v)))
			x = math.Round(x*1000) / 1000 // float32 → 3 decimales (sin ruido tipo 0.10000000149)
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return nil, fmt.Errorf("tg: valor no numérico en el tanque %d", num)
			}
			f[k] = x
		}
		t := Tanque{Numero: num, Producto: l[2:3], Estado: strings.TrimSpace(l[3:7]), Volumen: f[0], VolumenTC: f[1], Vacio: f[2], Altura: f[3], Agua: f[4], Temperatura: f[5], VolumenAgua: f[6]}
		t.evaluar()
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, errors.New("tg: la respuesta no trae tanques")
	}
	return out, nil
}

func abreviar(b []byte) string {
	if len(b) > 40 {
		b = b[:40]
	}
	return string(b)
}

// TLS habla con la consola por TCP (puerto de la tarjeta serie-IP, típicamente 10001).
type TLS struct {
	Dir     string
	Timeout time.Duration
}

func (t TLS) Leer(ctx context.Context) ([]Tanque, error) {
	to := t.Timeout
	if to == 0 {
		to = 5 * time.Second
	}
	d := net.Dialer{Timeout: to}
	c, err := d.DialContext(ctx, "tcp", t.Dir)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(to))
	if _, err := c.Write([]byte("\x01I20100\n")); err != nil {
		return nil, err
	}
	r := bufio.NewReader(io.LimitReader(c, 1<<16))
	resp, err := r.ReadBytes(0x03) // hasta ETX
	if err != nil {
		return nil, fmt.Errorf("tg: leyendo respuesta: %w", err)
	}
	return Parsear(resp)
}

// Estado es lo que ve la API.
type Estado struct {
	Configurado bool      `json:"configurado"`
	Conectado   bool      `json:"conectado"`
	Actualizado time.Time `json:"actualizado,omitempty"`
	Error       string    `json:"error,omitempty"`
	Tanques     []Tanque  `json:"tanques"`
}

// Monitor sondea la TG cada `Cada`. Un solo proceso sondea la TG (evita contención con el Fusion/WayneLink).
// Si pasan 3 intervalos sin lectura buena, los tanques se informan vacíos ("sin datos").
type Monitor struct {
	c     Conector
	cada  time.Duration
	log   *slog.Logger
	ahora func() time.Time

	mu  sync.Mutex
	ult []Tanque
	ok  time.Time
	err string
}

func NuevoMonitor(c Conector, cada time.Duration, log *slog.Logger) *Monitor {
	return &Monitor{c: c, cada: cada, log: log, ahora: time.Now}
}

func (m *Monitor) Ejecutar(ctx context.Context) {
	m.una(ctx)
	t := time.NewTicker(m.cada)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.una(ctx)
		}
	}
}

func (m *Monitor) una(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, m.cada)
	defer cancel()
	ts, err := m.c.Leer(cctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if m.err == "" && m.log != nil {
			m.log.Warn("TG sin respuesta", "err", err)
		}
		m.err = err.Error()
		return
	}
	m.ult, m.ok, m.err = ts, m.ahora(), ""
}

func (m *Monitor) Estado() Estado {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := Estado{Configurado: true, Error: m.err, Tanques: []Tanque{}}
	if !m.ok.IsZero() && m.ahora().Sub(m.ok) <= 3*m.cada {
		e.Conectado, e.Actualizado = true, m.ok
		e.Tanques = append(e.Tanques, m.ult...)
	} else if !m.ok.IsZero() {
		e.Actualizado = m.ok // última lectura buena, sin valores
	}
	return e
}

// Codificar arma una respuesta I20100 (lo usan las pruebas y sirve de referencia del formato).
func Codificar(fecha time.Time, ts []Tanque) []byte {
	var b bytes.Buffer
	b.WriteString("\x01I20100" + fecha.Format("0601021504") + "\n")
	for _, t := range ts {
		fmt.Fprintf(&b, "%02d%s%-4s07", t.Numero, t.Producto, t.Estado)
		for _, v := range []float64{t.Volumen, t.VolumenTC, t.Vacio, t.Altura, t.Agua, t.Temperatura, t.VolumenAgua} {
			var x [4]byte
			binary.BigEndian.PutUint32(x[:], math.Float32bits(float32(v)))
			fmt.Fprintf(&b, "%08X", binary.BigEndian.Uint32(x[:]))
		}
		b.WriteString("\n")
	}
	b.WriteString("&&0000\x03")
	return b.Bytes()
}
