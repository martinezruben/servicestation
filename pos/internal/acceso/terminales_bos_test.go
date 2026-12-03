package acceso

import (
	"errors"
	"testing"
)

func terminalBOS(id, nombre, clave string, v int) TerminalBOS {
	return TerminalBOS{ID: id, Nombre: nombre, Tipo: "pista", Activa: true, ClaveHash: hashSecreto(clave), Version: v}
}

func TestPrimerAplicadoDesactivaTerminalesLocalesYCierraSesiones(t *testing.T) {
	b := nuevoBanco(t)
	b.gerente()
	tokG, _, err := b.s.Login(b.clave2, "7391") // sesión en la terminal local 2
	if err != nil {
		t.Fatal(err)
	}
	res, err := b.s.AplicarTerminales([]TerminalBOS{terminalBOS("t-1", "Pista A", "clave-bos-1", 1)})
	if err != nil || res.Terminales != 1 || len(res.Rechazadas) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := b.s.Autenticar(b.clave2, tokG); err == nil {
		t.Fatal("la sesión en una terminal local debe cerrarse")
	}
	if _, _, err := b.s.Login(b.clave, "7391"); err == nil {
		t.Fatal("la terminal local ya no sirve")
	}
	// la terminal del BOS sí sirve (el usuario debe existir en el directorio)
	b.s.AplicarDirectorio([]PerfilBOS{{Nombre: "X", Permisos: []Permiso{VentaCrear}, Version: 1}}, []UsuarioBOS{usuarioBOS(b, "u-1", "Pedro", "X", "1357", 1)})
	if _, _, err := b.s.Login("clave-bos-1", "1357"); err != nil {
		t.Fatalf("terminal del BOS: %v", err)
	}
	// una terminal local creada después del primer aplicado no se toca (ya no se vuelve a desactivar)
	if res, _ := b.s.AplicarTerminales(nil); res.Terminales != 0 {
		t.Fatal("sin cambios")
	}
}

func TestTerminalesIdempotentesBajaYClaveNueva(t *testing.T) {
	b := nuevoBanco(t)
	b.s.AplicarDirectorio([]PerfilBOS{{Nombre: "X", Permisos: []Permiso{VentaCrear}, Version: 1}}, []UsuarioBOS{usuarioBOS(b, "u-1", "Pedro", "X", "1357", 1)})
	tb := terminalBOS("t-1", "Pista A", "k1", 1)
	b.s.AplicarTerminales([]TerminalBOS{tb})
	if res, _ := b.s.AplicarTerminales([]TerminalBOS{tb}); res.Terminales != 0 {
		t.Fatalf("repetir no cambia nada: %+v", res)
	}
	tok, _, err := b.s.Login("k1", "1357")
	if err != nil {
		t.Fatal(err)
	}
	// clave rotada en el BOS: la sesión abierta y la clave vieja dejan de valer
	tb.ClaveHash, tb.Version = hashSecreto("k2"), 2
	b.s.AplicarTerminales([]TerminalBOS{tb})
	if _, err := b.s.Autenticar("k1", tok); err == nil {
		t.Fatal("clave rotada cierra sesiones")
	}
	if _, _, err := b.s.Login("k1", "1357"); err == nil {
		t.Fatal("clave vieja no entra")
	}
	tok2, _, err := b.s.Login("k2", "1357")
	if err != nil {
		t.Fatalf("clave nueva: %v", err)
	}
	// baja en el BOS
	tb.Activa, tb.Version = false, 3
	b.s.AplicarTerminales([]TerminalBOS{tb})
	if _, err := b.s.Autenticar("k2", tok2); err == nil {
		t.Fatal("terminal dada de baja cierra sesiones")
	}
	if _, _, err := b.s.Login("k2", "1357"); err == nil {
		t.Fatal("terminal dada de baja no entra")
	}
}

func TestTerminalesConservanElBloqueoLocalYRechazanInvalidas(t *testing.T) {
	b := nuevoBanco(t)
	b.s.AplicarDirectorio(nil, []UsuarioBOS{usuarioBOS(b, "u-1", "Pedro", "X", "1357", 1)})
	tb := terminalBOS("t-1", "Pista A", "k1", 1)
	b.s.AplicarTerminales([]TerminalBOS{tb})
	for i := 0; i < b.s.MaxFallos; i++ {
		b.s.Login("k1", "0000")
	}
	if _, _, err := b.s.Login("k1", "1357"); err == nil {
		t.Fatal("la terminal debe estar bloqueada")
	}
	tb.Nombre, tb.Version = "Pista A2", 2 // el BOS cambia el nombre: el bloqueo local sigue
	b.s.AplicarTerminales([]TerminalBOS{tb})
	if _, _, err := b.s.Login("k1", "1357"); err == nil {
		t.Fatal("actualizar desde el BOS no desbloquea")
	}
	res, err := b.s.AplicarTerminales([]TerminalBOS{
		{ID: "t-2", Nombre: "Sin hash", Tipo: "pista", Activa: true, Version: 1},
		{ID: "t-3", Nombre: "Tipo malo", Tipo: "nave", Activa: true, ClaveHash: hashSecreto("x"), Version: 1},
		terminalBOS("t-4", "Clave repetida", "k1", 1),
		terminalBOS("t-5", "Buena", "k5", 1),
	})
	if err != nil || res.Terminales != 1 || len(res.Rechazadas) != 3 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestModoBOSBloqueaAdministracionLocalDeTerminalesPeroNoElDesbloqueo(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.s.ActivarModoBOS()
	if _, _, err := b.s.CrearTerminal(g, "Otra", "pista"); !errors.Is(err, ErrGestionadoBOS) {
		t.Fatalf("crear: %v", err)
	}
	if err := b.s.ActivarTerminal(g, b.t1, false); !errors.Is(err, ErrGestionadoBOS) {
		t.Fatalf("activar: %v", err)
	}
	if err := b.s.DesbloquearTerminal(g, b.t1); err != nil {
		t.Fatalf("desbloquear sigue local: %v", err)
	}
}
