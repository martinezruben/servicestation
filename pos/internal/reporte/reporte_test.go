package reporte

import (
	"strings"
	"testing"
	"time"

	"estacion/pos/internal/almacen"
)

func TestDinero(t *testing.T) {
	for in, esp := range map[float64]string{0: "0.00", 5: "5.00", 1234.5: "1,234.50", 1234567.891: "1,234,567.89", -10.5: "-10.50", 999.999: "1,000.00"} {
		if got := Dinero(in); got != esp {
			t.Errorf("Dinero(%v) = %q, esperaba %q", in, got, esp)
		}
	}
}

func turnoEjemplo() *almacen.Turno {
	ab := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) // 08:00 en Santo Domingo
	ce := time.Date(2026, 12, 3, 20, 30, 0, 0, time.UTC)
	cont, dif := 740.0, -10.5
	d := 4.0
	return &almacen.Turno{
		Operador: "u1", Estado: almacen.TurnoCerrado, Abierto: ab, Cerrado: &ce,
		Caras: []int{1, 2}, Ventas: 3, Canceladas: 1, Total: 1050.5,
		PorPago:          map[string]float64{"efectivo": 750.5, "tarjeta": 300},
		PorCara:          map[string]float64{"1": 500, "2": 550.5},
		EfectivoEsperado: 750.5, EfectivoContado: &cont, Diferencia: &dif,
		Totalizadores: []almacen.Tramo{{Cara: 2, Estado: almacen.TramoDiferencia, DiferenciaVolumen: &d}},
	}
}

func TestReporteDeTurnoCabeEnLaImpresora(t *testing.T) {
	txt := Turno(turnoEjemplo(), "Pedro Pérez", "EST01", Zona())
	for i, l := range strings.Split(txt, "\n") {
		if n := len([]rune(l)); n > Ancho {
			t.Errorf("línea %d mide %d (> %d): %q", i, n, Ancho, l)
		}
	}
	for _, esperado := range []string{"REPORTE DE TURNO", "Pedro Pérez", "03/12/2026 08:00", "03/12/2026 16:30", "1,050.50", "FALTANTE", "-10.50", "Cara 2 DIFERENCIA", "+4.00 gal", "Revisar con el supervisor", "Firma del operador"} {
		if !strings.Contains(txt, esperado) {
			t.Errorf("falta %q en:\n%s", esperado, txt)
		}
	}
}

func TestReporteParcialYSinDiferencias(t *testing.T) {
	tu := turnoEjemplo()
	tu.Estado, tu.Cerrado, tu.EfectivoContado, tu.Diferencia = almacen.TurnoAbierto, nil, nil, nil
	tu.Totalizadores = nil
	txt := Turno(tu, "Pedro", "", Zona())
	if !strings.Contains(txt, "PARCIAL") || !strings.Contains(txt, "(sin contar)") || strings.Contains(txt, "Revisar") || strings.Contains(txt, "Cerrado:") {
		t.Errorf("reporte parcial:\n%s", txt)
	}
}

func TestLineaLargaNoDesborda(t *testing.T) {
	if l := linea(strings.Repeat("x", 50), "1,234.00"); len([]rune(l)) > Ancho {
		t.Errorf("desborda: %d", len([]rune(l)))
	}
}
