package almacen

import (
	"database/sql"
	"path/filepath"
	"testing"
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
	if _, err := a.AbrirTurno("u1", "t", []int{2}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Crear(&Venta{ID: "y", RequestID: "ry", Cara: 2, Producto: 3, FormaPago: "efectivo", MontoPedido: 5, Token: "y", Operador: "u1"}); err != nil {
		t.Fatal(err)
	}
	tu, err := a.TurnoAbierto("u1")
	if err != nil || tu.Ventas != 0 {
		t.Fatalf("turno: %v %v", tu, err)
	}
	a.Cerrar()
	if a2, err := Abrir(ruta); err != nil { // reabrir no repite el ALTER
		t.Fatalf("segunda apertura: %v", err)
	} else {
		a2.Cerrar()
	}
}
