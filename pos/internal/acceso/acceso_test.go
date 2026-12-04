package acceso

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"estacion/pos/internal/almacen"
)

type banco struct {
	t      *testing.T
	s      *Servicio
	ahora  time.Time
	clave  string // terminal 1
	clave2 string
	t1, t2 string
}

func nuevoBanco(t *testing.T) *banco {
	t.Helper()
	alm, err := almacen.Abrir(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { alm.Cerrar() })
	s, err := Nuevo(alm.DB())
	if err != nil {
		t.Fatal(err)
	}
	b := &banco{t: t, s: s, ahora: time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)}
	s.Ahora = func() time.Time { return b.ahora }
	ta, c1, err := s.NuevaTerminal("Pista 1", "pista")
	if err != nil {
		t.Fatal(err)
	}
	tb, c2, _ := s.NuevaTerminal("Caja", "caja")
	b.clave, b.clave2, b.t1, b.t2 = c1, c2, ta.ID, tb.ID
	return b
}

// gerente inicial con PIN ya cambiado, devuelve su sesión (terminal 2 = caja)
func (b *banco) gerente() *Sesion {
	b.t.Helper()
	pin, err := b.s.PrimerGerente("Ruben")
	if err != nil {
		b.t.Fatal(err)
	}
	tok, ses, err := b.s.Login(b.clave2, pin)
	if err != nil {
		b.t.Fatal(err)
	}
	if !ses.Usuario.PinTemporal {
		b.t.Fatal("el PIN inicial debe ser temporal")
	}
	if err := b.s.CambiarPIN(ses, pin, "7391"); err != nil {
		b.t.Fatal(err)
	}
	ses, err = b.s.Autenticar(b.clave2, tok)
	if err != nil || ses.Usuario.PinTemporal {
		b.t.Fatalf("sesión tras cambiar PIN: %v %+v", err, ses)
	}
	return ses
}

func TestMatrizDePermisos(t *testing.T) {
	casos := []struct {
		p    Perfil
		perm Permiso
		ok   bool
	}{
		{Operario, VentaCrear, true}, {Operario, VentaCobrar, true}, {Operario, VentaVerPropias, true},
		{Operario, VentaVerTodas, false}, {Operario, VentaAnular, false}, {Operario, VentaReimprimir, false},
		{Operario, UsuariosVer, false}, {Operario, PreciosCambiar, false}, {Operario, ReportesTurno, false},
		{Asistente, VentaCrear, true}, {Asistente, VentaVerTodas, true}, {Asistente, VentaAnular, true},
		{Asistente, UsuariosResetPIN, true}, {Asistente, TerminalesDesbloquear, true},
		{Asistente, UsuariosAdministrar, false}, {Asistente, PreciosCambiar, false}, {Asistente, ConfigEditar, false},
		{Asistente, TerminalesAdministrar, false}, {Asistente, ReportesTodos, false},
		{Gerente, UsuariosAdministrar, true}, {Gerente, PreciosCambiar, true}, {Gerente, ConfigEditar, true},
		{Gerente, VentaAnular, true}, {Gerente, ReportesTodos, true}, {Gerente, TerminalesAdministrar, true},
	}
	for _, c := range casos {
		if got := c.p.tiene(c.perm); got != c.ok {
			t.Errorf("%s %s: got %v want %v", c.p, c.perm, got, c.ok)
		}
	}
}

func TestValidarPIN(t *testing.T) {
	for pin, want := range map[string]error{
		"1234": ErrPINDebil, "4321": ErrPINDebil, "0000": ErrPINDebil, "9999": ErrPINDebil,
		"123": ErrPINFormato, "12345": ErrPINFormato, "905172": ErrPINFormato, "1234567": ErrPINFormato, "12a4": ErrPINFormato, "": ErrPINFormato,
		"1357": nil, "4829": nil, "7391": nil,
	} {
		if err := validarPIN(pin); !errors.Is(err, want) {
			t.Errorf("%q: %v, esperaba %v", pin, err, want)
		}
	}
}

func TestPrimerGerenteSoloUnaVez(t *testing.T) {
	b := nuevoBanco(t)
	if _, err := b.s.PrimerGerente("Ruben"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.PrimerGerente("Otro"); !errors.Is(err, ErrYaInicializado) {
		t.Fatalf("esperaba ErrYaInicializado, got %v", err)
	}
}

func TestLoginSesionYTerminal(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	_, err := b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	if err != nil {
		t.Fatal(err)
	}
	tok, ses, err := b.s.Login(b.clave, "2468")
	if err != nil || ses.Usuario.Nombre != "Pedro" || ses.Usuario.Perfil != Operario {
		t.Fatalf("login: %v %+v", err, ses)
	}
	if _, err := b.s.Autenticar(b.clave, tok); err != nil {
		t.Fatalf("auth: %v", err)
	}
	// token robado usado desde otra terminal: no sirve
	if _, err := b.s.Autenticar(b.clave2, tok); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("token en otra terminal debe fallar: %v", err)
	}
	// sin clave de terminal
	if _, _, err := b.s.Login("", "2468"); !errors.Is(err, ErrTerminalInvalida) {
		t.Fatalf("login sin terminal: %v", err)
	}
	if _, _, err := b.s.Login("tk_inventada", "2468"); !errors.Is(err, ErrTerminalInvalida) {
		t.Fatalf("terminal desconocida: %v", err)
	}
	// un login nuevo en la misma terminal cierra el anterior
	_, _, err = b.s.Login(b.clave, "2468")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Autenticar(b.clave, tok); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("la sesión anterior debía cerrarse: %v", err)
	}
	// logout
	tok2, ses2, _ := b.s.Login(b.clave, "2468")
	if err := b.s.Logout(ses2); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Autenticar(b.clave, tok2); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("tras logout: %v", err)
	}
}

func TestExpiraPorInactividadYPorDuracionMaxima(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.CrearUsuario(g, "Pedro", Operario, "2468")

	tok, _, _ := b.s.Login(b.clave, "2468")
	b.ahora = b.ahora.Add(29 * time.Minute)
	if _, err := b.s.Autenticar(b.clave, tok); err != nil {
		t.Fatalf("a los 29 min sigue viva: %v", err)
	}
	b.ahora = b.ahora.Add(31 * time.Minute) // 31 min sin uso
	if _, err := b.s.Autenticar(b.clave, tok); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("debía vencer por inactividad: %v", err)
	}

	// con uso constante (cada 20 min) vive hasta las 12 h y no más
	inicio := b.ahora
	tok, _, _ = b.s.Login(b.clave, "2468")
	for b.ahora.Sub(inicio) < 11*time.Hour+59*time.Minute {
		b.ahora = b.ahora.Add(20 * time.Minute)
		if b.ahora.Sub(inicio) >= 12*time.Hour {
			break
		}
		if _, err := b.s.Autenticar(b.clave, tok); err != nil {
			t.Fatalf("venció antes de las 12 h (a las %v): %v", b.ahora.Sub(inicio), err)
		}
	}
	b.ahora = inicio.Add(12*time.Hour + time.Minute)
	if _, err := b.s.Autenticar(b.clave, tok); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("debía vencer por duración máxima: %v", err)
	}
}

func TestBloqueoDeTerminalPorFallos(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	for i := 0; i < 5; i++ {
		if _, _, err := b.s.Login(b.clave, "1111"); !errors.Is(err, ErrCredenciales) {
			t.Fatalf("intento %d: %v", i, err)
		}
	}
	// bloqueada: ni el PIN correcto entra
	_, _, err := b.s.Login(b.clave, "2468")
	var bl ErrBloqueada
	if !errors.As(err, &bl) {
		t.Fatalf("esperaba bloqueo, got %v", err)
	}
	// la otra terminal no se afecta
	if _, _, err := b.s.Login(b.clave2, "7391"); err != nil {
		t.Fatalf("otra terminal debe seguir: %v", err)
	}
	// vence el bloqueo (1 min)
	b.ahora = b.ahora.Add(61 * time.Second)
	if _, _, err := b.s.Login(b.clave, "2468"); err != nil {
		t.Fatalf("tras el bloqueo: %v", err)
	}
	// éxito reinicia contador: otros 4 fallos no bloquean
	for i := 0; i < 4; i++ {
		b.s.Login(b.clave, "1111")
	}
	if _, _, err := b.s.Login(b.clave, "2468"); err != nil {
		t.Fatalf("el contador debía haberse reiniciado: %v", err)
	}
}

func TestBloqueoEscalaYAsistenteDesbloquea(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	b.s.CrearUsuario(g, "Ana", Asistente, "1592")
	for i := 0; i < 5; i++ {
		b.s.Login(b.clave, "1111")
	}
	b.ahora = b.ahora.Add(61 * time.Second)
	b.s.Login(b.clave, "1111") // sexto fallo seguido → 2 min
	_, _, err := b.s.Login(b.clave, "2468")
	var bl ErrBloqueada
	if !errors.As(err, &bl) || bl.Hasta.Sub(b.ahora) < 119*time.Second {
		t.Fatalf("el segundo bloqueo debía ser de 2 min: %v %v", err, bl.Hasta.Sub(b.ahora))
	}
	// la asistente entra por la caja y desbloquea la terminal de pista
	_, as, err := b.s.Login(b.clave2, "1592")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.s.DesbloquearTerminal(as, b.t1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.s.Login(b.clave, "2468"); err != nil {
		t.Fatalf("tras desbloquear: %v", err)
	}
	// un operario no puede
	_, op, _ := b.s.Login(b.clave, "2468")
	if err := b.s.DesbloquearTerminal(op, b.t1); !errors.Is(err, ErrSinPermiso) {
		t.Fatalf("operario no desbloquea: %v", err)
	}
}

func TestGestionDeUsuarios(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	op, err := b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.CrearUsuario(g, "Ana", Asistente, "1592"); err != nil {
		t.Fatal(err)
	}
	// duplicados
	if _, err := b.s.CrearUsuario(g, "Otro", Operario, "2468"); !errors.Is(err, ErrPINEnUso) {
		t.Fatalf("PIN repetido: %v", err)
	}
	if _, err := b.s.CrearUsuario(g, "pedro", Operario, "8642"); !errors.Is(err, ErrNombreEnUso) {
		t.Fatalf("nombre repetido: %v", err)
	}
	if _, err := b.s.CrearUsuario(g, "Luis", Operario, "1234"); !errors.Is(err, ErrPINDebil) {
		t.Fatalf("PIN débil: %v", err)
	}
	if _, err := b.s.CrearUsuario(g, "Luis", "JEFE", "8642"); !errors.Is(err, ErrPerfil) {
		t.Fatalf("perfil inválido: %v", err)
	}
	if _, err := b.s.CrearUsuario(g, " ", Operario, "8642"); !errors.Is(err, ErrNombre) {
		t.Fatalf("nombre vacío: %v", err)
	}

	// solo el gerente administra
	_, as, _ := b.s.Login(b.clave, "1592")
	_, opS, _ := b.s.Login(b.clave2, "2468")
	for _, ses := range []*Sesion{as, opS} {
		if _, err := b.s.CrearUsuario(ses, "Luis", Operario, "8642"); !errors.Is(err, ErrSinPermiso) {
			t.Fatalf("%s no crea usuarios: %v", ses.Usuario.Perfil, err)
		}
		if _, err := b.s.ActualizarUsuario(ses, op.ID, Cambios{}); !errors.Is(err, ErrSinPermiso) {
			t.Fatalf("%s no edita usuarios: %v", ses.Usuario.Perfil, err)
		}
	}
	// visibilidad: operario no ve nada, asistente ve operarios y a sí misma, gerente todos
	if _, err := b.s.Usuarios(opS); !errors.Is(err, ErrSinPermiso) {
		t.Fatalf("operario no lista usuarios: %v", err)
	}
	l, _ := b.s.Usuarios(as)
	if len(l) != 2 { // Ana + Pedro, sin el gerente
		t.Fatalf("asistente ve %d usuarios: %+v", len(l), l)
	}
	if l, _ := b.s.Usuarios(g); len(l) != 3 {
		t.Fatalf("gerente ve %d usuarios", len(l))
	}
}

func TestResetPINYJerarquia(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	op, _ := b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	as2, _ := b.s.CrearUsuario(g, "Ana", Asistente, "1592")
	b.s.CrearUsuario(g, "Beto", Asistente, "8264")
	_, as, _ := b.s.Login(b.clave2, "1592")

	// el asistente reinicia el PIN de un operario; este queda con PIN temporal y sin sesiones
	tokOp, _, _ := b.s.Login(b.clave, "2468")
	if err := b.s.ResetPIN(as, op.ID, "3579"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Autenticar(b.clave, tokOp); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("sesiones del operario debían cerrarse: %v", err)
	}
	if _, _, err := b.s.Login(b.clave, "2468"); !errors.Is(err, ErrCredenciales) {
		t.Fatalf("el PIN viejo no debe servir: %v", err)
	}
	_, ses, err := b.s.Login(b.clave, "3579")
	if err != nil || !ses.Usuario.PinTemporal {
		t.Fatalf("PIN nuevo debe ser temporal: %v %+v", err, ses)
	}
	// no puede con otro asistente, ni con el gerente, ni consigo misma
	if err := b.s.ResetPIN(as, as2.ID, "6420"); !errors.Is(err, ErrSinPermiso) {
		t.Fatalf("asistente consigo misma: %v", err)
	}
	u, _ := b.s.Usuarios(g)
	for _, x := range u {
		if x.Nombre == "Beto" || x.Perfil == Gerente {
			if err := b.s.ResetPIN(as, x.ID, "6420"); !errors.Is(err, ErrSinPermiso) {
				t.Fatalf("asistente sobre %s: %v", x.Perfil, err)
			}
		}
	}
	// el operario no puede
	if err := b.s.ResetPIN(ses, op.ID, "6420"); !errors.Is(err, ErrSinPermiso) {
		t.Fatalf("operario: %v", err)
	}
	// el gerente puede con cualquiera
	if err := b.s.ResetPIN(g, as2.ID, "6420"); err != nil {
		t.Fatalf("gerente: %v", err)
	}
}

func TestCambiarPIN(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	tokA, ses, _ := b.s.Login(b.clave, "2468")
	tokB, _, _ := b.s.Login(b.clave2, "2468") // segunda sesión del mismo usuario

	if err := b.s.CambiarPIN(ses, "9999", "5731"); !errors.Is(err, ErrCredenciales) {
		t.Fatalf("PIN actual errado: %v", err)
	}
	if err := b.s.CambiarPIN(ses, "2468", "2468"); !errors.Is(err, ErrPINIgual) {
		t.Fatalf("igual: %v", err)
	}
	if err := b.s.CambiarPIN(ses, "2468", "1234"); !errors.Is(err, ErrPINDebil) {
		t.Fatalf("débil: %v", err)
	}
	if err := b.s.CambiarPIN(ses, "2468", "7391"); !errors.Is(err, ErrPINEnUso) { // PIN del gerente
		t.Fatalf("en uso: %v", err)
	}
	if err := b.s.CambiarPIN(ses, "2468", "5731"); err != nil {
		t.Fatal(err)
	}
	if a, err := b.s.Autenticar(b.clave, tokA); err != nil || a.Usuario.PinTemporal {
		t.Fatalf("la sesión actual sigue y ya no es temporal: %v %+v", err, a)
	}
	if _, err := b.s.Autenticar(b.clave2, tokB); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("la otra sesión debía cerrarse: %v", err)
	}
	if _, _, err := b.s.Login(b.clave, "5731"); err != nil {
		t.Fatalf("login con el PIN nuevo: %v", err)
	}
}

func TestDesactivarUsuarioYReglasPropias(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	op, _ := b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	tok, _, _ := b.s.Login(b.clave, "2468")

	no := false
	if _, err := b.s.ActualizarUsuario(g, g.Usuario.ID, Cambios{Activo: &no}); !errors.Is(err, ErrAutoModificacion) {
		t.Fatalf("gerente no se desactiva: %v", err)
	}
	p := Operario
	if _, err := b.s.ActualizarUsuario(g, g.Usuario.ID, Cambios{Perfil: &p}); !errors.Is(err, ErrAutoModificacion) {
		t.Fatalf("gerente no se degrada: %v", err)
	}
	if _, err := b.s.ActualizarUsuario(g, op.ID, Cambios{Activo: &no}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Autenticar(b.clave, tok); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("sesión del desactivado debe morir: %v", err)
	}
	if _, _, err := b.s.Login(b.clave, "2468"); !errors.Is(err, ErrCredenciales) {
		t.Fatalf("desactivado no entra: %v", err)
	}
	// su PIN y su nombre quedan libres
	if _, err := b.s.CrearUsuario(g, "Pedro", Operario, "2468"); err != nil {
		t.Fatalf("PIN/nombre liberados: %v", err)
	}
	// reactivar choca con el nuevo dueño del PIN
	yes := true
	if _, err := b.s.ActualizarUsuario(g, op.ID, Cambios{Activo: &yes}); err == nil {
		t.Fatal("reactivar con PIN o nombre ya tomado debe fallar")
	}
	// subir de perfil cierra sesiones abiertas y cambia permisos
	u, _ := b.s.CrearUsuario(g, "Ana", Operario, "1592")
	tokA, _, _ := b.s.Login(b.clave, "1592")
	as := Asistente
	if _, err := b.s.ActualizarUsuario(g, u.ID, Cambios{Perfil: &as}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Autenticar(b.clave, tokA); !errors.Is(err, ErrNoAutenticado) {
		t.Fatal("cambio de perfil cierra sesiones")
	}
	_, nueva, _ := b.s.Login(b.clave, "1592")
	if !nueva.Tiene(VentaAnular) {
		t.Fatal("ya debe tener permisos de asistente")
	}
}

func TestTerminales(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.CrearUsuario(g, "Ana", Asistente, "1592")
	b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	_, as, _ := b.s.Login(b.clave, "1592")
	_, op, _ := b.s.Login(b.clave2, "2468")

	if _, _, err := b.s.CrearTerminal(as, "Pista 2", "pista"); !errors.Is(err, ErrSinPermiso) {
		t.Fatalf("asistente no registra terminales: %v", err)
	}
	if _, err := b.s.Terminales(op); !errors.Is(err, ErrSinPermiso) {
		t.Fatalf("operario no lista terminales: %v", err)
	}
	if l, err := b.s.Terminales(as); err != nil || len(l) != 2 {
		t.Fatalf("asistente ve terminales: %v %d", err, len(l))
	}
	if _, _, err := b.s.CrearTerminal(g, "X", "nave"); !errors.Is(err, ErrNombre) && !errors.Is(err, ErrTipoTerminal) {
		t.Fatalf("tipo inválido: %v", err)
	}
	t3, clave3, err := b.s.CrearTerminal(g, "Pista 2", "pista")
	if err != nil {
		t.Fatal(err)
	}
	tok3, _, err := b.s.Login(clave3, "2468")
	if err != nil {
		t.Fatal(err)
	}
	// desactivar mata sus sesiones y le impide entrar
	if err := b.s.ActivarTerminal(g, t3.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Autenticar(clave3, tok3); !errors.Is(err, ErrNoAutenticado) {
		t.Fatalf("sesión de terminal desactivada: %v", err)
	}
	if _, _, err := b.s.Login(clave3, "2468"); !errors.Is(err, ErrTerminalInvalida) {
		t.Fatalf("login en terminal desactivada: %v", err)
	}
}

func TestAuditoriaNoGuardaPINs(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.CrearUsuario(g, "Pedro", Operario, "2468")
	b.s.Login(b.clave, "5555")
	b.s.Login(b.clave, "2468")
	rows, err := b.s.db.Query(`SELECT accion, detalle, usuario_id FROM accesos`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	acciones := map[string]int{}
	for rows.Next() {
		var a, d, u string
		rows.Scan(&a, &d, &u)
		acciones[a]++
		for _, pin := range []string{"2468", "5555", "7391"} {
			if d == pin {
				t.Fatalf("PIN en la auditoría: %s %s", a, d)
			}
		}
	}
	for _, a := range []string{"LOGIN", "PIN_FALLIDO", "USUARIO_CREADO", "TERMINAL_CREADA", "PIN_CAMBIADO"} {
		if acciones[a] == 0 {
			t.Errorf("falta auditoría %s: %v", a, acciones)
		}
	}
}
