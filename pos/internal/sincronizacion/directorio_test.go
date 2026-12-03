package sincronizacion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"estacion/pos/internal/acceso"
	"estacion/pos/internal/almacen"
	"estacion/pos/internal/servicio"
)

func montarDirectorio(t *testing.T) (*Cliente, *hostFalso, *acceso.Servicio, *almacen.Almacen) {
	t.Helper()
	alm, err := almacen.Abrir(filepath.Join(t.TempDir(), "pos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { alm.Cerrar() })
	acc, err := acceso.Nuevo(alm.DB())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := servicio.Nuevo(servicio.Config{DirFCC: "127.0.0.1:1", App: "POS1", WS: "POS01"}, alm, log)
	h := &hostFalso{clave: "k1"}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := Nuevo(Config{URL: srv.URL, Clave: "k1", Estacion: "EST01", Directorio: acc}, svc, alm, log)
	if err != nil {
		t.Fatal(err)
	}
	return c, h, acc, alm
}

func TestDirectorioBajaDelHostYAvanzaCursores(t *testing.T) {
	c, h, acc, alm := montarDirectorio(t)
	h.respuesta = Respuesta{
		Perfiles:       []acceso.PerfilBOS{{Nombre: "Cajero", Permisos: []acceso.Permiso{acceso.VentaCrear}, Version: 1}},
		Usuarios:       []acceso.UsuarioBOS{{ID: "u-1", Nombre: "Pedro", Perfil: "Cajero", Activo: true, Version: 1, Pin: &acceso.PinBOS{Idx: acc.IndicePIN("1357"), Version: 1}}},
		CursorPerfiles: "1", CursorUsuarios: "1"}
	if err := c.Ciclo(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.recibidas[0].CatalogoPermisos != catalogoPermisos {
		t.Fatalf("catálogo: %+v", h.recibidas[0])
	}
	if p, _ := alm.SyncGet(claveCursorPerfiles); p != "1" {
		t.Fatalf("cursor perfiles %q", p)
	}
	if u, _ := alm.SyncGet(claveCursorUsuarios); u != "1" {
		t.Fatalf("cursor usuarios %q", u)
	}
	var n int
	alm.DB().QueryRow(`SELECT count(*) FROM usuarios WHERE id='u-1' AND origen='bos' AND activo=1`).Scan(&n)
	if n != 1 {
		t.Fatal("el usuario no bajó")
	}
	// el siguiente ciclo manda los cursores
	h.respuesta = Respuesta{CursorPerfiles: "1", CursorUsuarios: "1"}
	c.Ciclo(context.Background())
	if s := h.recibidas[1]; s.CursorPerfiles != "1" || s.CursorUsuarios != "1" {
		t.Fatalf("cursores enviados: %+v", s)
	}
}

type dirRoto struct{ Directorio }

func (dirRoto) AplicarDirectorio([]acceso.PerfilBOS, []acceso.UsuarioBOS) (acceso.ResultadoDirectorio, error) {
	return acceso.ResultadoDirectorio{}, errors.New("disco lleno")
}

func TestDirectorioFallidoNoAvanzaCursoresYSeReportaElRechazo(t *testing.T) {
	c, h, _, alm := montarDirectorio(t)
	c.cfg.Directorio = dirRoto{c.cfg.Directorio}
	h.respuesta = Respuesta{Perfiles: []acceso.PerfilBOS{{Nombre: "X", Version: 1}}, CursorPerfiles: "5", CursorUsuarios: "5"}
	if err := c.Ciclo(context.Background()); err == nil {
		t.Fatal("debe fallar el ciclo")
	}
	if p, _ := alm.SyncGet(claveCursorPerfiles); p != "" {
		t.Fatalf("el cursor no avanza si falla: %q", p)
	}
	// un usuario rechazado por datos sí se avisa al host en el siguiente ciclo
	c2, h2, _, _ := montarDirectorio(t)
	h2.respuesta = Respuesta{Usuarios: []acceso.UsuarioBOS{{ID: "u-9", Nombre: "Sin Pin", Perfil: "X", Activo: true, Version: 1}}, CursorUsuarios: "1", CursorPerfiles: "0"}
	c2.Ciclo(context.Background())
	h2.respuesta = Respuesta{CursorUsuarios: "1", CursorPerfiles: "0"}
	c2.Ciclo(context.Background())
	if r := h2.recibidas[1].DirectorioRechazos; len(r) != 1 || r[0].ID != "u-9" {
		t.Fatalf("rechazos: %+v", r)
	}
}

// Un cambio de PIN hecho en el POS sale en cambios_pin hasta que el host lo confirma con ack_pin.
func TestCambioDePINSeReenvíaHastaElAckPIN(t *testing.T) {
	c, h, acc, alm := montarDirectorio(t)
	acc.UsarSecretoCadena([]byte("secreto-de-la-cadena-0123456789"))
	acc.ActivarModoBOS()
	pin := func(p string) *acceso.PinBOS { return &acceso.PinBOS{Idx: acc.IndicePIN(p), Version: 1} }
	h.respuesta = Respuesta{CursorPerfiles: "1", CursorUsuarios: "1",
		Usuarios: []acceso.UsuarioBOS{{ID: "u-1", Nombre: "Pedro", Perfil: "X", Activo: true, Version: 1, Pin: pin("1357")}}}
	c.Ciclo(context.Background())
	_, t1, _ := acc.NuevaTerminal("Pista 1", "pista")
	_, ses, err := acc.Login(t1, "1357")
	if err != nil {
		t.Fatal(err)
	}
	if err := acc.CambiarPIN(ses, "1357", "2468"); err != nil {
		t.Fatal(err)
	}
	h.respuesta = Respuesta{CursorPerfiles: "1", CursorUsuarios: "1"}
	for i := 0; i < 2; i++ { // sin ack se repite
		c.Ciclo(context.Background())
		cs := h.recibidas[len(h.recibidas)-1].CambiosPIN
		if len(cs) != 1 || cs[0].UsuarioID != "u-1" || cs[0].BaseVersion != 1 || cs[0].PinIdx != acc.IndicePIN("2468") {
			t.Fatalf("ciclo %d: %+v", i, cs)
		}
	}
	h.respuesta = Respuesta{CursorPerfiles: "1", CursorUsuarios: "1",
		AckPIN: []acceso.AckPIN{{UsuarioID: "u-1", Version: 2, Aceptado: true, PinIdx: acc.IndicePIN("2468")}}}
	c.Ciclo(context.Background())
	c.Ciclo(context.Background())
	if cs := h.recibidas[len(h.recibidas)-1].CambiosPIN; len(cs) != 0 {
		t.Fatalf("tras el ack no sube nada: %+v", cs)
	}
	var v int
	alm.DB().QueryRow(`SELECT pin_version FROM usuarios WHERE id='u-1'`).Scan(&v)
	if v != 2 {
		t.Fatalf("pin_version %d", v)
	}
}

func TestTerminalesBajanDelHostYAvanzaElCursor(t *testing.T) {
	c, h, acc, alm := montarDirectorio(t)
	acc.NuevaTerminal("Local", "pista") // terminal previa del POS: se desactiva con las del BOS
	h.respuesta = Respuesta{CursorPerfiles: "0", CursorUsuarios: "0", CursorTerminales: "1",
		Terminales: []acceso.TerminalBOS{{ID: "t-1", Nombre: "Pista A", Tipo: "pista", Activa: true, ClaveHash: hashHex("k1"), Version: 1}}}
	if err := c.Ciclo(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, _ := alm.SyncGet(claveCursorTerminales); v != "1" {
		t.Fatalf("cursor %q", v)
	}
	var n, locales int
	alm.DB().QueryRow(`SELECT count(*) FROM terminales WHERE id='t-1' AND origen='bos' AND activa=1`).Scan(&n)
	alm.DB().QueryRow(`SELECT count(*) FROM terminales WHERE origen='local' AND activa=1`).Scan(&locales)
	if n != 1 || locales != 0 {
		t.Fatalf("bos=%d locales activas=%d", n, locales)
	}
	h.respuesta = Respuesta{CursorPerfiles: "0", CursorUsuarios: "0", CursorTerminales: "1"}
	c.Ciclo(context.Background())
	if s := h.recibidas[1]; s.CursorTerminales != "1" {
		t.Fatalf("cursor enviado: %+v", s)
	}
}

func hashHex(x string) string { h := sha256.Sum256([]byte(x)); return hex.EncodeToString(h[:]) }

// La bitácora de accesos sube por lotes y se reenvía hasta que el host confirma con ack_auditoria.
func TestAuditoriaSubeHastaElAck(t *testing.T) {
	c, h, acc, alm := montarDirectorio(t)
	acc.NuevaTerminal("Pista 1", "pista") // deja eventos en la bitácora
	acc.NuevaTerminal("Pista 2", "pista")
	h.respuesta = Respuesta{}
	c.Ciclo(context.Background())
	if p := h.recibidas[0].Auditoria; len(p) != 2 || p[0].Accion != "TERMINAL_CREADA" || p[0].ID >= p[1].ID {
		t.Fatalf("lote: %+v", p)
	}
	c.Ciclo(context.Background()) // sin ack: se reenvía (más el evento que dejó aplicar el directorio)
	evs := h.recibidas[1].Auditoria
	if len(evs) != 3 || evs[0].ID != h.recibidas[0].Auditoria[0].ID {
		t.Fatalf("reenvío: %+v", evs)
	}
	// ack de algo que no se envió: se ignora
	h.respuesta = Respuesta{AckAuditoria: evs[2].ID + 100}
	c.Ciclo(context.Background())
	if v, _ := alm.SyncGet(claveAckAuditoria); v != "" {
		t.Fatalf("ack ajeno aceptado: %q", v)
	}
	// ack parcial: solo sale lo posterior
	h.respuesta = Respuesta{AckAuditoria: evs[0].ID}
	c.Ciclo(context.Background())
	h.respuesta = Respuesta{}
	c.Ciclo(context.Background())
	if r := h.recibidas[len(h.recibidas)-1].Auditoria; len(r) != 2 || r[0].ID != evs[1].ID {
		t.Fatalf("tras ack parcial: %+v", r)
	}
	h.respuesta = Respuesta{AckAuditoria: evs[2].ID}
	c.Ciclo(context.Background())
	c.Ciclo(context.Background())
	if r := h.recibidas[len(h.recibidas)-1].Auditoria; len(r) != 0 {
		t.Fatalf("tras el ack total no sube nada: %+v", r)
	}
}
