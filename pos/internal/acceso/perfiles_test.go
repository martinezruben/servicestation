package acceso

import "testing"

// El permiso es del perfil: cambiar el perfil cambia a TODOS sus usuarios, sin tocar al usuario.
func TestPermisosSonDelPerfil(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	for _, n := range []struct{ nombre, pin string }{{"Pedro", "2468"}, {"Ana", "1357"}} {
		if _, err := b.s.CrearUsuario(g, n.nombre, Operario, n.pin); err != nil {
			t.Fatal(err)
		}
	}
	_, p, _ := b.s.Login(b.clave, "2468")
	tokA, a, _ := b.s.Login(b.clave2, "1357")
	if p.Tiene(VentaAnular) || a.Tiene(VentaAnular) {
		t.Fatal("operario de fábrica no anula")
	}
	ok, err := b.s.GuardarPerfil("OPERARIO", append(Permisos(Operario), VentaAnular), 1, "bos")
	if err != nil || !ok {
		t.Fatalf("guardar: %v %v", ok, err)
	}
	a2, err := b.s.Autenticar(b.clave2, tokA)
	if err != nil || !a2.Tiene(VentaAnular) {
		t.Fatalf("la sesión abierta debe ver el cambio del perfil: %v", err)
	}
	_, p2, _ := b.s.Login(b.clave, "2468")
	if !p2.Tiene(VentaAnular) {
		t.Fatal("todos los usuarios del perfil ven el cambio")
	}
	// versión vieja se ignora
	if ok, _ := b.s.GuardarPerfil("OPERARIO", Permisos(Operario), 1, "bos"); ok {
		t.Fatal("versión repetida debe ignorarse")
	}
	// quitar permisos
	b.s.GuardarPerfil("OPERARIO", []Permiso{VentaCrear}, 2, "bos")
	a3, _ := b.s.Autenticar(b.clave2, tokA)
	if a3.Tiene(VentaAnular) || !a3.Tiene(VentaCrear) || a3.Tiene(VentaCobrar) {
		t.Fatalf("permisos tras quitar: %v", a3.ListaPermisos())
	}
}

// Perfil inexistente o dañado = sin permisos.
func TestPerfilDesconocidoOCorruptoNiega(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	b.s.db.Exec(`UPDATE perfiles SET permisos='{no es json' WHERE nombre='OPERARIO'`)
	_, p, err := b.s.Login(b.clave, "2468")
	if err != nil || len(p.ListaPermisos()) != 0 || p.Tiene(VentaCrear) {
		t.Fatalf("perfil corrupto debe negar todo: %v %v", err, p.ListaPermisos())
	}
	b.s.db.Exec(`DELETE FROM perfiles WHERE nombre='OPERARIO'`)
	_, p, _ = b.s.Login(b.clave, "2468")
	if p.Tiene(VentaCrear) {
		t.Fatal("perfil inexistente debe negar")
	}
}

// Reabrir no pisa un perfil que bajó del BOS.
func TestFabricaNoPisaPerfilGuardado(t *testing.T) {
	b := nuevoBanco(t)
	b.s.GuardarPerfil("OPERARIO", []Permiso{VentaCrear}, 5, "bos")
	if _, err := Nuevo(b.s.db); err != nil {
		t.Fatal(err)
	}
	var n int
	b.s.db.QueryRow(`SELECT version FROM perfiles WHERE nombre='OPERARIO'`).Scan(&n)
	if n != 5 {
		t.Fatalf("versión %d", n)
	}
}
