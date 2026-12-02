package almacen

import (
	"path/filepath"
	"strings"
	"testing"
)

// Una base creada antes de CANCELANDO trae el índice de cara activa sin ese estado: al abrir se reemplaza.
func TestAbrirActualizaIndiceDeCaraActiva(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "pos.db")
	a, err := Abrir(ruta)
	if err != nil {
		t.Fatal(err)
	}
	a.db.Exec(`DROP INDEX ux_cara_activa`)
	if _, err := a.db.Exec(`CREATE UNIQUE INDEX ux_cara_activa ON ventas(cara) WHERE estado IN ('CREADA','AUTORIZANDO','AUTORIZADA','ABIERTA','DESPACHANDO')`); err != nil {
		t.Fatal(err)
	}
	a.Cerrar()

	a, err = Abrir(ruta)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Cerrar()
	var sql string
	if err := a.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name='ux_cara_activa'`).Scan(&sql); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, "CANCELANDO") {
		t.Fatalf("el índice no se actualizó: %s", sql)
	}
	// abrir otra vez no falla
	a.Cerrar()
	if a, err = Abrir(ruta); err != nil {
		t.Fatal(err)
	}
}
