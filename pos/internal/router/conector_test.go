package router

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"estacion/pos/internal/fcc"
)

// Las respuestas son las capturadas en el Fusion de laboratorio (sonda, 3 dic 2026).
func p(s string) []string { return strings.Split(strings.TrimSuffix(s, "|"), "|") }

const (
	pumpsCfg = "PUMPS=4|P004VISIBLE=Y|P001HOSES=3|MID=1|CID=2|__PP=1"
	grades   = "GRADES=5|G005GNR=9|G005L01=999.9|G004GNR=6|G004L01=999.9|G003GNR=3|G003L01=999.9|G002GNR=7|G002L01=999.9|G001GNR=8|G001L01=999.9|__PP=1"
	totals   = "HOSES=3|H3TV=30.5|H3TM=300.25|H3SV=0.00000|H2TV=20.00000|H2TM=200.0|H2SV=0.00000|H1TV=10.00000|H1TM=100.0|H1SV=0.00000|__PP=1"
)

func fusionFalso(t *testing.T, estados int) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		c, err := l.Accept()
		l.Close()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		resp := func(ev, ps string) {
			c.Write(Codificar(Mensaje{Usuario: "", Tipo: "POST", Evento: ev, Destino: "192.168.1.2:38350", Origen: "127.0.0.1:50069", Params: p(ps)}))
		}
		for {
			m, err := Leer(r)
			if err != nil {
				return
			}
			switch {
			case m.Evento == "REQ_FCRT_PUMPS_CONFIG":
				resp("RES_FCRT_PUMPS_CONFIG", pumpsCfg)
			case m.Evento == "REQ_FCRT_GRADES_CONFIG":
				resp("RES_FCRT_GRADES_CONFIG", grades)
			case strings.HasPrefix(m.Evento, "REQ_PUMP_GET_TOTALS_ID_"):
				resp("RES_"+strings.TrimPrefix(m.Evento, "REQ_"), totals)
			case m.Evento == "REQ_PUMP_STATUS_ID_000":
				for _, n := range []string{"003", "004", "002", "001"}[:estados] {
					c.Write(Codificar(Mensaje{Usuario: "GUEST", Tipo: "POST", Evento: "EVT_PUMP_STATUS_CHANGE_ID_" + n, Params: p("SU=|ST=ERROR|PR=0.0|__PP=1")}))
				}
			}
		}
	}()
	return l.Addr().String()
}

func conectarFalso(t *testing.T, estados int) fcc.Conector {
	t.Helper()
	cn, err := ConectarFCC(fusionFalso(t, estados), "POS1", "POS01")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cn.Cerrar)
	return cn
}

func TestPreciosPorProducto(t *testing.T) {
	pr, err := conectarFalso(t, 4).Precios()
	if err != nil {
		t.Fatal(err)
	}
	if len(pr) != 5 || pr[3] != 999.9 || pr[9] != 999.9 || pr[7] != 999.9 {
		t.Fatalf("%v", pr)
	}
}

func TestTotalesDeTodasLasMangueras(t *testing.T) {
	ts, err := conectarFalso(t, 4).Totales()
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 12 { // 4 surtidores x 3 mangueras
		t.Fatalf("%d totalizadores", len(ts))
	}
	for _, x := range ts {
		if x.Dispositivo == 2 && x.Manguera == 3 && (x.Volumen != 30.5 || x.Monto != 300.25) {
			t.Fatalf("%+v", x)
		}
	}
}

func TestEstadosYEventos(t *testing.T) {
	cn := conectarFalso(t, 4)
	est, err := cn.Estados()
	if err != nil {
		t.Fatal(err)
	}
	if len(est) != 4 || est[1] != "FDC_ERRORSTATE" || est[4] != "FDC_ERRORSTATE" {
		t.Fatalf("%v", est)
	}
	// los mismos cambios de estado también salen como eventos
	for i := 0; i < 4; i++ {
		select {
		case e := <-cn.Notificar():
			if e.Estado == nil || e.Estado.Estado != "FDC_ERRORSTATE" {
				t.Fatalf("%+v", e)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("sin evento")
		}
	}
}

func TestEstadoDesconocidoNoSeDisfrazaDeFDC(t *testing.T) {
	if normalizarEstado("IDLE") != "ROUTER_IDLE" || normalizarEstado("ERROR") != "FDC_ERRORSTATE" {
		t.Fatal("normalización")
	}
}

func TestEstadosIncompletosDanTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("espera 5 s")
	}
	if _, err := conectarFalso(t, 2).Estados(); err != fcc.ErrTimeout {
		t.Fatalf("esperaba timeout, got %v", err)
	}
}

func TestOperacionesDeEscrituraSiguenSinImplementar(t *testing.T) {
	cn := conectarFalso(t, 4)
	if cn.Autorizar(1, 10, "t", false, nil) != fcc.ErrNoImplementado || cn.CambiarPrecios(map[int]float64{3: 1}) != fcc.ErrNoImplementado {
		t.Fatal("deberían seguir sin implementar")
	}
}
