package sincronizacion

import (
	"context"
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

type dirRoto struct{}

func (dirRoto) AplicarDirectorio([]acceso.PerfilBOS, []acceso.UsuarioBOS) (acceso.ResultadoDirectorio, error) {
	return acceso.ResultadoDirectorio{}, errors.New("disco lleno")
}

func TestDirectorioFallidoNoAvanzaCursoresYSeReportaElRechazo(t *testing.T) {
	c, h, _, alm := montarDirectorio(t)
	c.cfg.Directorio = dirRoto{}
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
