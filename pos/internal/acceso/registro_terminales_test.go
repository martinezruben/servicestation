package acceso

import (
	"errors"
	"testing"
	"time"
)

// terminal del BOS sin clave: IP y dispositivo, pendiente de registrar
func pendiente(id, disp, ip string, v int) TerminalBOS {
	return TerminalBOS{ID: id, Nombre: "Pista " + id, Tipo: "pista", Activa: true, IP: ip, Dispositivo: disp, Version: v}
}

func (b *banco) conUsuario() {
	b.t.Helper()
	b.s.AplicarDirectorio([]PerfilBOS{{Nombre: "X", Permisos: []Permiso{VentaCrear}, Version: 1}}, []UsuarioBOS{usuarioBOS(b, "u-1", "Pedro", "X", "1357", 1)})
}

func TestRegistroPorCodigoDeExtremoAExtremo(t *testing.T) {
	b := nuevoBanco(t)
	g := b.gerente()
	b.conUsuario()
	// el alta del BOS es la primera terminal BOS: desactiva las locales, así que el gerente se saca antes la sesión de un código
	if res, err := b.s.AplicarTerminales([]TerminalBOS{pendiente("t-1", "serial:ABC123", "192.168.1.50", 1)}); err != nil || res.Terminales != 1 || len(res.Rechazadas) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	// pendiente: sin código no se puede registrar y nada abre sesión
	if _, _, err := b.s.Registrar("serial:ABC123", "192.168.1.50", "123456"); !errors.Is(err, ErrCodigoInvalido) {
		t.Fatalf("sin código generado: %v", err)
	}
	codigo, vence, err := b.s.generarCodigo("t-1", "gerente")
	if err != nil || len(codigo) != 6 || !vence.After(b.ahora) {
		t.Fatalf("%q %v %v", codigo, vence, err)
	}
	_ = g
	t1, clave, err := b.s.Registrar("serial:ABC123", "192.168.1.50", codigo)
	if err != nil || clave == "" || !t1.Registrada {
		t.Fatalf("registro: %v %v", t1, err)
	}
	if _, _, err := b.s.Login(clave, "1357"); err != nil {
		t.Fatalf("la terminal registrada entra: %v", err)
	}
	// el código es de un solo uso
	if _, _, err := b.s.Registrar("serial:ABC123", "192.168.1.50", codigo); !errors.Is(err, ErrCodigoInvalido) {
		t.Fatalf("segundo uso: %v", err)
	}
	// sube al BOS el hash (nunca la clave) hasta el ack
	r, _ := b.s.RegistrosPorSubir()
	if len(r) != 1 || r[0].ID != "t-1" || r[0].ClaveHash != hashSecreto(clave) || r[0].IP != "192.168.1.50" {
		t.Fatalf("%+v", r)
	}
	b.s.AplicarAckTerminales([]AckTerminal{{ID: "t-1", ClaveHash: hashSecreto(clave)}})
	if r, _ := b.s.RegistrosPorSubir(); len(r) != 0 {
		t.Fatal("el ack cierra el registro")
	}
	// el BOS reenvía la terminal sin clave (cambió el nombre): se conserva la clave del POS
	nueva := pendiente("t-1", "serial:ABC123", "192.168.1.50", 2)
	nueva.Nombre = "Pista Norte"
	b.s.AplicarTerminales([]TerminalBOS{nueva})
	if _, _, err := b.s.Login(clave, "1357"); err != nil {
		t.Fatalf("la clave sigue valiendo: %v", err)
	}
}

func TestRegistroRechazos(t *testing.T) {
	b := nuevoBanco(t)
	b.AplicarYPreparar(pendiente("t-1", "serial:A", "192.168.1.50", 1))
	// dispositivo desconocido
	if _, _, err := b.s.Registrar("serial:OTRO", "192.168.1.50", "123456"); !errors.Is(err, ErrDispositivoDesconocido) {
		t.Fatalf("desconocido: %v", err)
	}
	codigo, _, _ := b.s.generarCodigo("t-1", "x")
	// IP distinta: obligatoria
	if _, _, err := b.s.Registrar("serial:A", "192.168.1.99", codigo); !errors.Is(err, ErrIPNoCoincide) {
		t.Fatalf("IP: %v", err)
	}
	// código equivocado: 5 intentos y se anula aunque luego llegue el correcto
	mal := "000000"
	if mal == codigo {
		mal = "111111"
	}
	for i := 0; i < MaxIntentosCodigo; i++ {
		if _, _, err := b.s.Registrar("serial:A", "192.168.1.50", mal); !errors.Is(err, ErrCodigoInvalido) {
			t.Fatalf("intento %d: %v", i, err)
		}
	}
	if _, _, err := b.s.Registrar("serial:A", "192.168.1.50", codigo); !errors.Is(err, ErrCodigoInvalido) {
		t.Fatalf("tras 5 fallos el código queda anulado: %v", err)
	}
	// vencido
	codigo, _, _ = b.s.generarCodigo("t-1", "x")
	b.ahora = b.ahora.Add(CodigoVida + time.Second)
	if _, _, err := b.s.Registrar("serial:A", "192.168.1.50", codigo); !errors.Is(err, ErrCodigoInvalido) {
		t.Fatalf("vencido: %v", err)
	}
	// terminal sin IP o dispositivo no puede ni generar código
	if _, _, err := b.s.generarCodigo("t-no", "x"); !errors.Is(err, ErrNoExiste) {
		t.Fatalf("inexistente: %v", err)
	}
}

func TestBOSSinClaveExigeIPyDispositivo(t *testing.T) {
	b := nuevoBanco(t)
	for _, x := range []TerminalBOS{pendiente("a", "", "192.168.1.5", 1), pendiente("b", "s:1", "", 1), pendiente("c", "s:2", "no-es-ip", 1)} {
		res, _ := b.s.AplicarTerminales([]TerminalBOS{x})
		if res.Terminales != 0 || len(res.Rechazadas) != 1 {
			t.Fatalf("%s debía rechazarse: %+v", x.ID, res)
		}
	}
	// dispositivo repetido en otra terminal
	b.s.AplicarTerminales([]TerminalBOS{pendiente("d", "s:9", "192.168.1.6", 1)})
	if res, _ := b.s.AplicarTerminales([]TerminalBOS{pendiente("e", "s:9", "192.168.1.7", 1)}); len(res.Rechazadas) != 1 {
		t.Fatalf("dispositivo repetido: %+v", res)
	}
}

func TestCambioDeDispositivoVuelveAPendienteYReRegistroRotaLaClave(t *testing.T) {
	b := nuevoBanco(t)
	b.AplicarYPreparar(pendiente("t-1", "serial:A", "192.168.1.50", 1))
	b.conUsuario()
	cod, _, _ := b.s.generarCodigo("t-1", "x")
	_, clave1, err := b.s.Registrar("serial:A", "192.168.1.50", cod)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, _ := b.s.Login(clave1, "1357")
	// re-registro (p. ej. app reinstalada): la clave vieja y su sesión dejan de valer
	cod, _, err = b.s.generarCodigo("t-1", "x")
	if err != nil {
		t.Fatalf("una terminal registrada puede volver a registrarse: %v", err)
	}
	_, clave2, err := b.s.Registrar("serial:A", "192.168.1.50", cod)
	if err != nil || clave2 == clave1 {
		t.Fatalf("%v", err)
	}
	if _, err := b.s.Autenticar(clave1, tok); err == nil {
		t.Fatal("la sesión con la clave vieja debe cerrarse")
	}
	if _, _, err := b.s.Login(clave1, "1357"); err == nil {
		t.Fatal("la clave vieja no entra")
	}
	// el BOS cambia el equipo: vuelve a pendiente y la clave del POS ya no sirve
	b.s.AplicarTerminales([]TerminalBOS{pendiente("t-1", "serial:NUEVO", "192.168.1.50", 2)})
	if _, _, err := b.s.Login(clave2, "1357"); err == nil {
		t.Fatal("con otro dispositivo hay que registrar de nuevo")
	}
	// el BOS cambia solo la IP: sigue registrada, pero ahora solo vale desde la IP nueva
	cod, _, _ = b.s.generarCodigo("t-1", "x")
	_, clave3, _ := b.s.Registrar("serial:NUEVO", "192.168.1.50", cod)
	b.s.AplicarTerminales([]TerminalBOS{pendiente("t-1", "serial:NUEVO", "192.168.1.60", 3)})
	if err := b.s.VerificarOrigen(clave3, "192.168.1.50"); !errors.Is(err, ErrIPNoCoincide) {
		t.Fatalf("IP vieja: %v", err)
	}
	if err := b.s.VerificarOrigen(clave3, "192.168.1.60"); err != nil {
		t.Fatalf("IP nueva: %v", err)
	}
}

func TestVerificarOrigenSinIPNoLimita(t *testing.T) {
	b := nuevoBanco(t)
	if err := b.s.VerificarOrigen(b.clave, "10.1.1.1"); err != nil {
		t.Fatalf("terminal local sin IP: %v", err)
	}
	if err := b.s.VerificarOrigen("tk_inventada", "10.1.1.1"); err != nil {
		t.Fatalf("clave desconocida la rechaza la autenticación, no el origen: %v", err)
	}
}

// AplicarYPreparar da de alta terminales del BOS (la primera desactiva las locales).
func (b *banco) AplicarYPreparar(ts ...TerminalBOS) {
	b.t.Helper()
	if res, err := b.s.AplicarTerminales(ts); err != nil || len(res.Rechazadas) != 0 {
		b.t.Fatalf("%+v %v", res, err)
	}
}
