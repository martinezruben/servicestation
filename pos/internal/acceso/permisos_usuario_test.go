package acceso

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func tienenTodos(t *testing.T, s *Sesion, ps []Permiso) {
	t.Helper()
	for _, p := range ps {
		if !s.Tiene(p) {
			t.Errorf("falta %s", p)
		}
	}
}

// El permiso es del usuario: lo que diga su fila manda, no su perfil.
func TestElPermisoEsDelUsuarioNoDelPerfil(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	u, err := b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	if err != nil {
		t.Fatal(err)
	}
	tok, ses, err := b.s.Login(b.clave, "2468")
	if err != nil {
		t.Fatal(err)
	}
	tienenTodos(t, ses, Permisos(Operario))
	if ses.Tiene(PreciosCambiar) {
		t.Fatal("un operario no cambia precios")
	}
	// el BOS (más adelante) podrá darle o quitarle permisos: se simula tocando la fila
	if _, err := b.s.db.Exec(`UPDATE usuarios SET permisos=? WHERE id=?`, `["venta.crear","venta.ver_propias","precios.cambiar"]`, u.ID); err != nil {
		t.Fatal(err)
	}
	ses, err = b.s.Autenticar(b.clave, tok)
	if err != nil {
		t.Fatal(err)
	}
	if !ses.Tiene(PreciosCambiar) || ses.Tiene(VentaCobrar) {
		t.Errorf("debía regir la lista del usuario: %v", ses.ListaPermisos())
	}
	// una lista dañada cae al rol de fábrica, nunca a "todo permitido"
	b.s.db.Exec(`UPDATE usuarios SET permisos='no es json' WHERE id=?`, u.ID)
	ses, _ = b.s.Autenticar(b.clave, tok)
	if ses.Tiene(PreciosCambiar) || !ses.Tiene(VentaCobrar) {
		t.Errorf("lista dañada: %v", ses.ListaPermisos())
	}
}

func TestCambiarPerfilActualizaSusPermisos(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	u, _ := b.s.CrearUsuario(g, "Luis", Operario, "8642")
	asist := Asistente
	if _, err := b.s.ActualizarUsuario(g, u.ID, Cambios{Perfil: &asist}); err != nil {
		t.Fatal(err)
	}
	_, ses, err := b.s.Login(b.clave, "8642")
	if err != nil {
		t.Fatal(err)
	}
	tienenTodos(t, ses, Permisos(Asistente))
	if ses.Tiene(PreciosCambiar) {
		t.Error("asistente no cambia precios")
	}
}

// Bases anteriores (sin la columna) se migran con el rol de fábrica de cada perfil.
func TestMigraBaseSinColumnaDePermisos(t *testing.T) {
	ruta := filepath.Join(t.TempDir(), "vieja.db")
	db, err := sql.Open("sqlite", "file:"+ruta)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE usuarios(id TEXT PRIMARY KEY, nombre TEXT NOT NULL, perfil TEXT NOT NULL, pin_idx TEXT NOT NULL,
		pin_temporal INTEGER NOT NULL DEFAULT 0, activo INTEGER NOT NULL DEFAULT 1, creado TEXT NOT NULL, actualizado TEXT NOT NULL);
		INSERT INTO usuarios VALUES('u1','Vieja Gerente','GERENTE','x',0,1,'a','a'),('u2','Viejo Operario','OPERARIO','y',0,1,'a','a');`); err != nil {
		t.Fatal(err)
	}
	if _, err := Nuevo(db); err != nil {
		t.Fatalf("migración: %v", err)
	}
	var g, o string
	db.QueryRow(`SELECT permisos FROM usuarios WHERE id='u1'`).Scan(&g)
	db.QueryRow(`SELECT permisos FROM usuarios WHERE id='u2'`).Scan(&o)
	if g != jsonPermisos(Permisos(Gerente)) || o != jsonPermisos(Permisos(Operario)) {
		t.Errorf("permisos migrados:\n gerente=%s\n operario=%s", g, o)
	}
	if _, err := Nuevo(db); err != nil { // reabrir no repite el ALTER
		t.Fatalf("segunda apertura: %v", err)
	}
}
