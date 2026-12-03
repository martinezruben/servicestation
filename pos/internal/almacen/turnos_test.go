package almacen

import (
	"database/sql"
	"path/filepath"
	"testing"

	"estacion/pos/internal/venta"
)

// Una base creada antes de los turnos (sin ventas.turno_id) se abre y sigue funcionando.
func TestMigraBaseSinTurnos(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "vieja.db")
	db, err := sql.Open("sqlite", "file:"+ruta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(esquema); err != nil {
		t.Fatal(err)
	}
	db.Exec(`INSERT INTO ventas(id,request_id,cara,producto,forma_pago,monto_pedido,estado,token,creada,actualizada) VALUES('x','rx',1,3,'efectivo',10,'CERRADA','x','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`)
	db.Close()

	a, err := Abrir(ruta)
	if err != nil {
		t.Fatalf("migración: %v", err)
	}
	defer a.Cerrar()
	if _, err := a.AbrirTurno("u1", "t", []int{2}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Crear(&Venta{ID: "y", RequestID: "ry", Cara: 2, Producto: 3, FormaPago: "efectivo", MontoPedido: 5, Token: "y", Operador: "u1"}); err != nil {
		t.Fatal(err)
	}
	tu, err := a.TurnoAbierto("u1")
	if err != nil || tu.Ventas != 0 {
		t.Fatalf("turno: %v %v", tu, err)
	}
	// la tabla de huérfanas anterior también se migra
	a.Huerfana(1, 5, "t", 10, 2, "Payable")
	if n := a.HuerfanasPendientes(); n != 1 {
		t.Fatalf("huérfanas pendientes: %d", n)
	}
	a.Cerrar()
	if a2, err := Abrir(ruta); err != nil { // reabrir no repite el ALTER
		t.Fatalf("segunda apertura: %v", err)
	} else {
		a2.Cerrar()
	}
}

func ventaCerrada(t *testing.T, a *Almacen, id, op string, cara int, vol, monto float64) {
	t.Helper()
	if _, _, err := a.Crear(&Venta{ID: id, RequestID: "r" + id, Cara: cara, Producto: 3, FormaPago: "efectivo", MontoPedido: monto, Token: id, Operador: op}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []venta.Estado{venta.Autorizando, venta.Autorizada, venta.Abierta, venta.Despachando, venta.Colgada, venta.Cobrando} {
		if err := a.Transicion(id, s, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Transicion(id, venta.Cerrada, "", map[string]any{"monto": monto, "volumen": vol}); err != nil {
		t.Fatal(err)
	}
}

func abrirAlm(t *testing.T) *Almacen {
	a, err := Abrir(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Cerrar() })
	return a
}

func tramo(t *testing.T, tu *Turno, cara int) Tramo {
	t.Helper()
	for _, x := range tu.Totalizadores {
		if x.Cara == cara {
			return x
		}
	}
	t.Fatalf("sin tramo de la cara %d: %+v", cara, tu.Totalizadores)
	return Tramo{}
}

func TestCuadrePorTotalizador(t *testing.T) {
	a := abrirAlm(t)
	ini := map[int]Lectura{1: {1000, 5000}, 2: {200, 900}, 3: {50, 100}}
	if _, err := a.AbrirTurno("u1", "t", []int{1, 2, 3}, ini); err != nil {
		t.Fatal(err)
	}
	ventaCerrada(t, a, "a", "u1", 1, 10, 50)
	ventaCerrada(t, a, "b", "u1", 2, 5, 25)
	// la cara 3 despachó 4 galones (20) que el POS no registró
	fin := map[int]Lectura{1: {1010, 5050}, 2: {205, 925}, 3: {54, 120}}
	tu, err := a.CerrarTurno("u1", 75, fin)
	if err != nil {
		t.Fatal(err)
	}
	if x := tramo(t, tu, 1); x.Estado != TramoOK || *x.DiferenciaVolumen != 0 || x.VendidoVolumen != 10 {
		t.Errorf("cara 1: %+v", x)
	}
	if x := tramo(t, tu, 2); x.Estado != TramoOK {
		t.Errorf("cara 2: %+v", x)
	}
	x := tramo(t, tu, 3)
	if x.Estado != TramoDiferencia || *x.DiferenciaVolumen != 4 || *x.DiferenciaMonto != 20 {
		t.Errorf("cara 3 debía marcar diferencia de 4 gal / 20: %+v", x)
	}
}

func TestCuadreSinLecturaYCambioDeCaras(t *testing.T) {
	a := abrirAlm(t)
	if _, err := a.AbrirTurno("u1", "t", []int{1, 2}, map[int]Lectura{1: {100, 500}, 2: {10, 50}}); err != nil {
		t.Fatal(err)
	}
	ventaCerrada(t, a, "a", "u1", 2, 3, 15)
	// suelta la 2 (lectura 13/65) y toma la 3 (sin lectura: el Fusion no respondió)
	tu, err := a.CambiarCaras("u1", []int{1, 3}, map[int]Lectura{1: {100, 500}, 2: {13, 65}})
	if err != nil {
		t.Fatal(err)
	}
	if x := tramo(t, tu, 2); x.Activa || x.Estado != TramoOK {
		t.Errorf("la cara soltada cierra su tramo y cuadra: %+v", x)
	}
	if x := tramo(t, tu, 3); !x.Activa || x.Estado != TramoAbierto || x.Inicial != nil {
		t.Errorf("cara nueva sin lectura inicial: %+v", x)
	}
	// no retoma la 2 en el mismo turno
	if _, err := a.CambiarCaras("u1", []int{1, 2, 3}, nil); err != ErrCaraYaUsada {
		t.Errorf("retomar cara soltada: %v", err)
	}
	// al cerrar sin lectura (Fusion caído) los tramos quedan SIN_LECTURA, no se inventa un cuadre
	tu, err = a.CerrarTurno("u1", 15, nil)
	if err != nil {
		t.Fatal(err)
	}
	if x := tramo(t, tu, 1); x.Estado != TramoSinLectura || x.DiferenciaVolumen != nil {
		t.Errorf("sin lectura final: %+v", x)
	}
	if x := tramo(t, tu, 3); x.Estado != TramoSinLectura {
		t.Errorf("cara 3: %+v", x)
	}
}
