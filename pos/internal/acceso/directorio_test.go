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

// activa el modo BOS con un usuario del BOS ya bajado y con sesión abierta; devuelve su token
func bancoBOS(t *testing.T) (*banco, string) {
	b := nuevoBanco(t)
	if err := b.s.UsarSecretoCadena([]byte("secreto-de-la-cadena-0123456789")); err != nil {
		t.Fatal(err)
	}
	b.s.ActivarModoBOS()
	u := usuarioBOS(b, "u-1", "Pedro", "X", "1357", 1)
	u.Pin.Temporal = true
	if res, err := b.s.AplicarDirectorio([]PerfilBOS{{Nombre: "X", Permisos: []Permiso{VentaCrear}, Version: 1}}, []UsuarioBOS{u}); err != nil || res.Usuarios != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	tok, s, err := b.s.Login(b.clave, "1357")
	if err != nil || !s.Usuario.PinTemporal {
		t.Fatalf("login: %v", err)
	}
	return b, tok
}

func TestSecretoDeLaCadena(t *testing.T) {
	b := nuevoBanco(t)
	antes := b.s.IndicePIN("1357")
	if err := b.s.UsarSecretoCadena([]byte("corto")); err == nil {
		t.Fatal("un secreto corto no se acepta")
	}
	b.s.UsarSecretoCadena([]byte("secreto-de-la-cadena-0123456789"))
	if b.s.IndicePIN("1357") == antes {
		t.Fatal("el índice debe depender del secreto de la cadena")
	}
	// determinista: otro POS con el mismo secreto calcula lo mismo (es lo que hace el BOS)
	o := nuevoBanco(t)
	o.s.UsarSecretoCadena([]byte("secreto-de-la-cadena-0123456789"))
	if o.s.IndicePIN("1357") != b.s.IndicePIN("1357") {
		t.Fatal("mismo secreto, mismo índice")
	}
}

func TestCambioDePINSubeAlBOSHastaElAck(t *testing.T) {
	b, tok := bancoBOS(t)
	s, _ := b.s.Autenticar(b.clave, tok)
	if err := b.s.CambiarPIN(s, "1357", "2468"); err != nil {
		t.Fatal(err)
	}
	cs, err := b.s.CambiosPIN()
	if err != nil || len(cs) != 1 || cs[0].UsuarioID != "u-1" || cs[0].BaseVersion != 1 || cs[0].PinIdx != b.s.IndicePIN("2468") {
		t.Fatalf("pendientes: %+v %v", cs, err)
	}
	// sin ack se reenvía igual
	if cs, _ = b.s.CambiosPIN(); len(cs) != 1 {
		t.Fatal("debe reenviarse")
	}
	// ack de un PIN que ya no es el guardado: no cierra nada
	b.s.AplicarAckPIN([]AckPIN{{UsuarioID: "u-1", Version: 2, Aceptado: true, PinIdx: "otro"}})
	if cs, _ = b.s.CambiosPIN(); len(cs) != 1 {
		t.Fatal("un ack ajeno no cierra el cambio")
	}
	b.s.AplicarAckPIN([]AckPIN{{UsuarioID: "u-1", Version: 2, Aceptado: true, PinIdx: b.s.IndicePIN("2468")}})
	if cs, _ = b.s.CambiosPIN(); len(cs) != 0 {
		t.Fatalf("tras el ack no queda nada: %+v", cs)
	}
	// y el BOS ya manda la versión 2 con el mismo idx: no cambia nada ni cierra sesiones
	u := usuarioBOS(b, "u-1", "Pedro", "X", "2468", 2)
	b.s.AplicarDirectorio(nil, []UsuarioBOS{u})
	if _, _, err := b.s.Login(b.clave, "2468"); err != nil {
		t.Fatalf("entra con el PIN nuevo: %v", err)
	}
}

func TestSegundoCambioConservaLaVersionBaseYNoSeCierraConElAckViejo(t *testing.T) {
	b, tok := bancoBOS(t)
	s, _ := b.s.Autenticar(b.clave, tok)
	b.s.CambiarPIN(s, "1357", "2468")
	tok2, s2, _ := b.s.Login(b.clave, "2468")
	_ = tok2
	b.s.CambiarPIN(s2, "2468", "9753")
	cs, _ := b.s.CambiosPIN()
	if len(cs) != 1 || cs[0].BaseVersion != 1 || cs[0].PinIdx != b.s.IndicePIN("9753") {
		t.Fatalf("base original y PIN último: %+v", cs)
	}
	// llega el ack del primer envío (2468): el segundo cambio sigue pendiente
	b.s.AplicarAckPIN([]AckPIN{{UsuarioID: "u-1", Version: 2, Aceptado: true, PinIdx: b.s.IndicePIN("2468")}})
	if cs, _ = b.s.CambiosPIN(); len(cs) != 1 {
		t.Fatal("el segundo cambio sigue pendiente")
	}
}

func TestConflictoDePINGanaElBOS(t *testing.T) {
	b, tok := bancoBOS(t)
	s, _ := b.s.Autenticar(b.clave, tok)
	b.s.CambiarPIN(s, "1357", "2468") // cambio local sobre la versión 1
	tokL, _, _ := b.s.Login(b.clave, "2468")
	// mientras tanto el BOS reseteó el PIN (versión 2) y rechaza el cambio del POS
	b.s.AplicarAckPIN([]AckPIN{{UsuarioID: "u-1", Version: 2, Aceptado: false, PinIdx: b.s.IndicePIN("2468")}})
	u := usuarioBOS(b, "u-1", "Pedro", "X", "8642", 2)
	u.Pin.Temporal = true
	b.s.AplicarDirectorio(nil, []UsuarioBOS{u})
	if cs, _ := b.s.CambiosPIN(); len(cs) != 0 {
		t.Fatalf("no debe quedar nada por subir: %+v", cs)
	}
	if _, err := b.s.Autenticar(b.clave, tokL); err == nil {
		t.Fatal("el PIN del BOS cierra la sesión del PIN local")
	}
	if _, _, err := b.s.Login(b.clave, "2468"); err == nil {
		t.Fatal("el PIN local descartado ya no entra")
	}
	if _, s, err := b.s.Login(b.clave, "8642"); err != nil || !s.Usuario.PinTemporal {
		t.Fatalf("entra con el PIN del BOS: %v", err)
	}
	// el directorio con una versión de PIN igual o menor no pisa un cambio local pendiente
	b2, tok2 := bancoBOS(t)
	s2, _ := b2.s.Autenticar(b2.clave, tok2)
	b2.s.CambiarPIN(s2, "1357", "2468")
	nombre := usuarioBOS(b2, "u-1", "Pedro Pérez", "X", "1357", 2) // solo cambió el nombre; PIN versión 1
	nombre.Pin.Version = 1
	b2.s.AplicarDirectorio(nil, []UsuarioBOS{nombre})
	if cs, _ := b2.s.CambiosPIN(); len(cs) != 1 {
		t.Fatal("el cambio local pendiente sobrevive a un cambio de nombre en el BOS")
	}
	if _, _, err := b2.s.Login(b2.clave, "2468"); err != nil {
		t.Fatalf("sigue valiendo el PIN local: %v", err)
	}
}
