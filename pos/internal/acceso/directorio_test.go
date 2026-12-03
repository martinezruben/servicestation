package acceso

import (
	"path/filepath"

	"errors"
	"estacion/pos/internal/almacen"
	"testing"
)

func usuarioBOS(b *banco, id, nombre, perfil, pin string, v int) UsuarioBOS {
	return UsuarioBOS{ID: id, Nombre: nombre, Perfil: perfil, Activo: true, Version: v,
		Pin: &PinBOS{Idx: b.s.IndicePIN(pin), Version: v}}
}

func TestDirectorioPrimerAplicadoDesactivaLocalesYCierraSesiones(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	tok, _, _ := b.s.Login(b.clave, "7391")
	_ = tok
	b.s.CrearUsuario(g, "Local", Operario, "2468")
	tokL, _, err := b.s.Login(b.clave, "2468")
	if err != nil {
		t.Fatal(err)
	}
	res, err := b.s.AplicarDirectorio(
		[]PerfilBOS{{Nombre: "Cajero", Permisos: []Permiso{VentaCrear, VentaCobrar}, Version: 1}},
		[]UsuarioBOS{usuarioBOS(b, "u-1", "Pedro", "cajero", "1357", 1)})
	if err != nil || res.Perfiles != 1 || res.Usuarios != 1 || len(res.Rechazados) != 0 {
		t.Fatalf("aplicar: %+v %v", res, err)
	}
	if _, err := b.s.Autenticar(b.clave, tokL); err == nil {
		t.Fatal("la sesión de un usuario local debe cerrarse al activar el directorio del BOS")
	}
	if _, _, err := b.s.Login(b.clave, "2468"); err == nil {
		t.Fatal("el usuario local queda desactivado")
	}
	_, s, err := b.s.Login(b.clave, "1357")
	if err != nil || s.Usuario.Perfil != "CAJERO" || !s.Tiene(VentaCobrar) || s.Tiene(VentaAnular) {
		t.Fatalf("usuario del BOS: %v %+v %v", err, s, s != nil && s.Tiene(VentaCobrar))
	}
}

func TestDirectorioIdempotenteBajaYCambioDePerfil(t *testing.T) {
	b := nuevoBanco(t)
	perf := []PerfilBOS{{Nombre: "Cajero", Permisos: []Permiso{VentaCrear}, Version: 1}}
	u := usuarioBOS(b, "u-1", "Pedro", "Cajero", "1357", 1)
	b.s.AplicarDirectorio(perf, []UsuarioBOS{u})
	res, _ := b.s.AplicarDirectorio(perf, []UsuarioBOS{u}) // repetido
	if res.Perfiles != 0 || res.Usuarios != 0 {
		t.Fatalf("repetir no cambia nada: %+v", res)
	}
	tok, s, _ := b.s.Login(b.clave, "1357")
	if s.Tiene(VentaCobrar) {
		t.Fatal("aún no tiene cobrar")
	}
	// el BOS cambia el PERFIL: la sesión abierta lo ve sin tocar al usuario
	b.s.AplicarDirectorio([]PerfilBOS{{Nombre: "Cajero", Permisos: []Permiso{VentaCrear, VentaCobrar}, Version: 2}}, nil)
	s, err := b.s.Autenticar(b.clave, tok)
	if err != nil || !s.Tiene(VentaCobrar) {
		t.Fatalf("cambio de perfil: %v", err)
	}
	// baja: cierra la sesión de inmediato
	u.Activo, u.Version, u.Pin = false, 2, nil
	res, _ = b.s.AplicarDirectorio(nil, []UsuarioBOS{u})
	if res.Usuarios != 1 {
		t.Fatalf("baja: %+v", res)
	}
	if _, err := b.s.Autenticar(b.clave, tok); err == nil {
		t.Fatal("la baja cierra la sesión")
	}
	if _, _, err := b.s.Login(b.clave, "1357"); err == nil {
		t.Fatal("dado de baja no entra")
	}
	// reset de PIN en el BOS (versión nueva, PIN temporal) cierra sesiones y obliga a cambiarlo
	u.Activo, u.Version = true, 3
	u.Pin = &PinBOS{Idx: b.s.IndicePIN("2468"), Version: 3, Temporal: true}
	b.s.AplicarDirectorio(nil, []UsuarioBOS{u})
	tok2, s2, err := b.s.Login(b.clave, "2468")
	if err != nil || !s2.Usuario.PinTemporal {
		t.Fatalf("PIN reseteado: %v", err)
	}
	u.Version, u.Pin = 4, &PinBOS{Idx: b.s.IndicePIN("9753"), Version: 4}
	b.s.AplicarDirectorio(nil, []UsuarioBOS{u})
	if _, err := b.s.Autenticar(b.clave, tok2); err == nil {
		t.Fatal("un PIN nuevo cierra las sesiones abiertas")
	}
}

func TestDirectorioRechazaConflictosSinPararElResto(t *testing.T) {
	b := nuevoBanco(t)
	res, err := b.s.AplicarDirectorio(nil, []UsuarioBOS{
		usuarioBOS(b, "u-1", "Pedro", "X", "1357", 1),
		usuarioBOS(b, "u-2", "pedro", "X", "2468", 1), // mismo nombre
		usuarioBOS(b, "u-3", "Ana", "X", "1357", 1),   // mismo PIN
		{ID: "u-4", Nombre: "Sin Pin", Perfil: "X", Activo: true, Version: 1},
		usuarioBOS(b, "u-5", "Luis", "X", "8642", 1),
	})
	if err != nil || res.Usuarios != 2 || len(res.Rechazados) != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, _, err := b.s.Login(b.clave, "8642"); err != nil {
		t.Fatalf("el resto se aplica: %v", err)
	}
}

func TestModoBOSBloqueaAdministracionLocal(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.ActivarModoBOS()
	if _, err := b.s.CrearUsuario(g, "Pedro", Operario, "2468"); !errors.Is(err, ErrGestionadoBOS) {
		t.Fatalf("crear: %v", err)
	}
	if err := b.s.ResetPIN(g, "x", "2468"); !errors.Is(err, ErrGestionadoBOS) {
		t.Fatalf("reset: %v", err)
	}
	if _, err := b.s.ActualizarUsuario(g, "x", Cambios{}); !errors.Is(err, ErrGestionadoBOS) {
		t.Fatalf("actualizar: %v", err)
	}
	if _, err := b.s.PrimerGerente("Otro"); !errors.Is(err, ErrGestionadoBOS) {
		t.Fatalf("primer gerente: %v", err)
	}
}

func TestMigraUsuariosAntiguos(t *testing.T) {
	alm, err := almacen.Abrir(filepath.Join(t.TempDir(), "v.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer alm.Cerrar()
	// tabla como la dejaba la versión anterior (sin origen/version/pin_version)
	if _, err := alm.DB().Exec(`CREATE TABLE usuarios(id TEXT PRIMARY KEY, nombre TEXT NOT NULL, perfil TEXT NOT NULL, pin_idx TEXT NOT NULL,
		pin_temporal INTEGER NOT NULL DEFAULT 0, activo INTEGER NOT NULL DEFAULT 1, creado TEXT NOT NULL, actualizado TEXT NOT NULL);
		INSERT INTO usuarios VALUES('u-old','Viejo','OPERARIO','x',0,1,'t','t')`); err != nil {
		t.Fatal(err)
	}
	if _, err := Nuevo(alm.DB()); err != nil {
		t.Fatal(err)
	}
	var o string
	var v int
	if err := alm.DB().QueryRow(`SELECT origen,version FROM usuarios WHERE id='u-old'`).Scan(&o, &v); err != nil || o != "local" || v != 0 {
		t.Fatalf("migración: %v %q %d", err, o, v)
	}
	if _, err := Nuevo(alm.DB()); err != nil { // segunda vez: idempotente
		t.Fatal(err)
	}
}
