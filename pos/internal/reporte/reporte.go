// Package reporte arma los textos imprimibles. El POS solo entrega el texto; imprimirlo es cosa de la terminal.
package reporte

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"estacion/pos/internal/almacen"
)

// Ancho de la impresora térmica de 58 mm (Sunmi V2/H10) en la fuente normal.
const Ancho = 32

// Zona de la estación (República Dominicana no usa horario de verano). Si el sistema no trae la base de zonas,
// se usa UTC−4 fijo.
func Zona() *time.Location {
	if l, err := time.LoadLocation("America/Santo_Domingo"); err == nil {
		return l
	}
	return time.FixedZone("AST", -4*3600)
}

// Dinero formatea con separador de miles y dos decimales: 1,234.50
func Dinero(x float64) string {
	neg := x < 0
	if neg {
		x = -x
	}
	s := strconv.FormatFloat(x, 'f', 2, 64)
	ent, dec, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range ent {
		if i > 0 && (len(ent)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := b.String() + "." + dec
	if neg {
		out = "-" + out
	}
	return out
}

func linea(izq, der string) string {
	hueco := Ancho - len([]rune(izq)) - len([]rune(der))
	if hueco < 1 {
		hueco = 1
		r := []rune(izq)
		if max := Ancho - len([]rune(der)) - 1; max > 0 && len(r) > max {
			izq = string(r[:max])
		}
	}
	return izq + strings.Repeat(" ", hueco) + der
}

func centro(s string) string {
	n := len([]rune(s))
	if n >= Ancho {
		return s
	}
	return strings.Repeat(" ", (Ancho-n)/2) + s
}

func fecha(t time.Time, loc *time.Location) string { return t.In(loc).Format("02/01/2006 15:04") }

// Turno devuelve el reporte de cierre (o parcial, si sigue abierto) listo para imprimir a 32 columnas.
// operador es el nombre a mostrar; estacion puede ir vacío.
func Turno(t *almacen.Turno, operador, estacion string, loc *time.Location) string {
	var b strings.Builder
	w := func(s string) { b.WriteString(s + "\n") }
	sep := strings.Repeat("-", Ancho)
	w(centro("REPORTE DE TURNO"))
	if estacion != "" {
		w(centro(estacion))
	}
	if t.Estado == almacen.TurnoAbierto {
		w(centro("** PARCIAL: TURNO ABIERTO **"))
	}
	w(sep)
	w(linea("Operador:", operador))
	w(linea("Abierto:", fecha(t.Abierto, loc)))
	if t.Cerrado != nil {
		w(linea("Cerrado:", fecha(*t.Cerrado, loc)))
	}
	cs := make([]string, len(t.Caras))
	for i, c := range t.Caras {
		cs[i] = strconv.Itoa(c)
	}
	w(linea("Surtidores:", strings.Join(cs, ",")))
	w(sep)
	w(linea("Ventas cobradas:", strconv.Itoa(t.Ventas)))
	if t.Canceladas > 0 {
		w(linea("Canceladas/fallidas:", strconv.Itoa(t.Canceladas)))
	}
	w(linea("TOTAL RD$", Dinero(t.Total)))
	w(sep)
	w("Por forma de pago")
	for _, k := range ordenado(t.PorPago) {
		w(linea("  "+k, Dinero(t.PorPago[k])))
	}
	w("Por surtidor")
	cc := make([]int, 0, len(t.PorCara))
	for k := range t.PorCara {
		n, _ := strconv.Atoi(k)
		cc = append(cc, n)
	}
	sort.Ints(cc)
	for _, c := range cc {
		w(linea("  Cara "+strconv.Itoa(c), Dinero(t.PorCara[strconv.Itoa(c)])))
	}
	w(sep)
	w("Efectivo")
	w(linea("  Esperado", Dinero(t.EfectivoEsperado)))
	if t.EfectivoContado != nil {
		w(linea("  Contado", Dinero(*t.EfectivoContado)))
		d := *t.Diferencia
		etiqueta := "CUADRADO"
		if d < 0 {
			etiqueta = "FALTANTE"
		} else if d > 0 {
			etiqueta = "SOBRANTE"
		}
		w(linea("  "+etiqueta, Dinero(d)))
	} else {
		w("  (sin contar)")
	}
	if hayRevision(t) {
		w(sep)
		w("Totalizadores")
		for _, x := range t.Totalizadores {
			switch x.Estado {
			case almacen.TramoDiferencia:
				w(linea(fmt.Sprintf("  Cara %d DIFERENCIA", x.Cara), fmt.Sprintf("%+.2f gal", *x.DiferenciaVolumen)))
			case almacen.TramoSinLectura:
				w(linea(fmt.Sprintf("  Cara %d", x.Cara), "sin lectura"))
			}
		}
		w("Revisar con el supervisor")
	}
	w(sep)
	w("")
	w("")
	w(centro("______________________"))
	w(centro("Firma del operador"))
	w("")
	return b.String()
}

func hayRevision(t *almacen.Turno) bool {
	for _, x := range t.Totalizadores {
		if x.Estado == almacen.TramoDiferencia || x.Estado == almacen.TramoSinLectura {
			return true
		}
	}
	return false
}

func ordenado(m map[string]float64) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
