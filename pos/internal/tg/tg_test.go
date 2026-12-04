package tg

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

var f0 = time.Date(2026, 12, 4, 10, 30, 0, 0, time.UTC)

func muestra() []Tanque {
	return []Tanque{
		{Numero: 1, Producto: "1", Volumen: 8000, VolumenTC: 7950, Vacio: 2000, Altura: 60.5, Agua: 0.2, Temperatura: 82.5, VolumenAgua: 3},
		{Numero: 2, Producto: "2", Volumen: 1000, VolumenTC: 990, Vacio: 9000, Altura: 12, Agua: 2.5, Temperatura: 80, VolumenAgua: 40},
	}
}

func TestParsearIdaYVuelta(t *testing.T) {
	ts, err := Parsear(Codificar(f0, muestra()))
	if err != nil || len(ts) != 2 {
		t.Fatalf("%v %v", ts, err)
	}
	a, b := ts[0], ts[1]
	if a.Numero != 1 || a.Producto != "1" || a.Volumen != 8000 || a.Vacio != 2000 || a.Altura != 60.5 || a.NivelPct != 80 || len(a.Alertas) != 0 {
		t.Errorf("tanque 1: %+v", a)
	}
	if b.NivelPct != 10 || len(b.Alertas) != 2 || b.Alertas[0] != "BAJO" || b.Alertas[1] != "AGUA" {
		t.Errorf("tanque 2 debe alertar BAJO y AGUA: %+v", b)
	}
}

func TestParsearNoDejaRuidoDeFloat32(t *testing.T) {
	ts, _ := Parsear(Codificar(f0, []Tanque{{Numero: 1, Producto: "1", Volumen: 7200, Vacio: 2800, Agua: 0.1, Temperatura: 82.1, Altura: 54.2}}))
	if ts[0].Agua != 0.1 || ts[0].Temperatura != 82.1 || ts[0].Altura != 54.2 {
		t.Errorf("%+v", ts[0])
	}
}

func TestParsearRechazaBasura(t *testing.T) {
	for _, mala := range []string{"", "\x019999\x03", "\x01I201002610041030\n01X0000" + "07ZZ\n&&0000\x03", "\x01I201002610041030\n&&0000\x03", "\x01I201002610041030\n0110000" + "07FFFFFFFF\n&&0000\x03", "\x01I201002610041030\n01"} {
		if _, err := Parsear([]byte(mala)); err == nil {
			t.Errorf("debió fallar: %q", mala)
		}
	}
}

func TestTLSLeeDeUnServidorTCP(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	go func() {
		c, _ := l.Accept()
		buf := make([]byte, 16)
		n, _ := c.Read(buf)
		if string(buf[:n]) == "\x01I20100\n" {
			c.Write(Codificar(f0, muestra()))
		}
		c.Close()
	}()
	ts, err := TLS{Dir: l.Addr().String(), Timeout: 2 * time.Second}.Leer(context.Background())
	if err != nil || len(ts) != 2 {
		t.Fatalf("%v %v", ts, err)
	}
}

type falso struct {
	ts  []Tanque
	err error
}

func (f *falso) Leer(context.Context) ([]Tanque, error) { return f.ts, f.err }

func TestMonitorSinDatosNuncaInventaNiArrastra(t *testing.T) {
	f := &falso{ts: muestra()}
	now := f0
	m := NuevoMonitor(f, time.Minute, nil)
	m.ahora = func() time.Time { return now }
	if e := m.Estado(); e.Conectado || len(e.Tanques) != 0 || !e.Configurado {
		t.Fatalf("antes de leer: %+v", e)
	}
	m.una(context.Background())
	if e := m.Estado(); !e.Conectado || len(e.Tanques) != 2 {
		t.Fatalf("tras leer: %+v", e)
	}
	f.ts, f.err = nil, errors.New("sin respuesta")
	now = now.Add(2 * time.Minute)
	m.una(context.Background())
	if e := m.Estado(); !e.Conectado || len(e.Tanques) != 2 || e.Error == "" {
		t.Fatalf("un fallo aislado aún conserva la lectura reciente: %+v", e)
	}
	now = now.Add(2 * time.Minute) // > 3 intervalos desde la última buena
	if e := m.Estado(); e.Conectado || len(e.Tanques) != 0 || e.Actualizado.IsZero() {
		t.Fatalf("vencido: sin datos, con la hora de la última buena: %+v", e)
	}
	f.ts, f.err = muestra(), nil
	m.una(context.Background())
	if e := m.Estado(); !e.Conectado || e.Error != "" {
		t.Fatalf("recupera: %+v", e)
	}
}
