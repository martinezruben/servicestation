// Package sincronizacion habla con el host maestro. Siempre llama el POS (funciona detrás del firewall de la
// estación): en cada ciclo manda resultados y recibe órdenes de precio nuevas y cancelaciones.
// Contrato: contratos/sync-host.md.
package sincronizacion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"estacion/pos/internal/acceso"
	"estacion/pos/internal/almacen"
	"estacion/pos/internal/servicio"
)

const (
	claveCursor           = "cursor_ordenes"
	claveCursorPerfiles   = "cursor_perfiles"
	claveCursorUsuarios   = "cursor_usuarios"
	claveCursorTerminales = "cursor_terminales"
	claveAckAuditoria     = "ack_auditoria"
	loteAuditoria         = 200
	catalogoPermisos      = 1 // versión de contratos/permisos.md
)

// Directorio: lo que el cliente necesita del módulo de acceso para aplicar usuarios y perfiles del BOS.
type Directorio interface {
	AplicarDirectorio([]acceso.PerfilBOS, []acceso.UsuarioBOS) (acceso.ResultadoDirectorio, error)
	CambiosPIN() ([]acceso.CambioPIN, error)
	AplicarAckPIN([]acceso.AckPIN) error
	Auditoria(desde int64, limite int) ([]acceso.EventoAcceso, error)
	AplicarTerminales([]acceso.TerminalBOS) (acceso.ResultadoTerminales, error)
	RegistrosPorSubir() ([]acceso.RegistroTerminal, error)
	AplicarAckTerminales([]acceso.AckTerminal) error
}

// Config del cliente. Clave es la clave de la estación (Authorization: Bearer).
type Config struct {
	URL       string // base del host, p. ej. https://host.ejemplo.do
	Clave     string
	Estacion  string
	Intervalo time.Duration // por defecto 30 s; el host puede cambiarlo con intervalo_seg
	HTTP      *http.Client
	// Directorio (opcional): si está, el POS pide y aplica perfiles y usuarios del BOS.
	Directorio Directorio
}

type Cliente struct {
	cfg Config
	svc *servicio.Servicio
	alm *almacen.Almacen
	log *slog.Logger

	rechazadas  map[string]string
	rechazosDir map[string]string
	intervalo   time.Duration
	fallos      int
	ultimoErr   string

	emu           sync.Mutex // protege lo que lee Estado()
	ultimoOK      time.Time
	ultimoIntento time.Time
}

// Nuevo valida la configuración. Una URL http solo se acepta hacia localhost (la clave viajaría en claro).
func Nuevo(cfg Config, svc *servicio.Servicio, alm *almacen.Almacen, log *slog.Logger) (*Cliente, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("URL del host inválida: %q", cfg.URL)
	}
	if u.Scheme != "https" {
		h, _, _ := net.SplitHostPort(u.Host)
		if h == "" {
			h = u.Hostname()
		}
		ip := net.ParseIP(h)
		if u.Scheme != "http" || !(h == "localhost" || (ip != nil && ip.IsLoopback())) {
			return nil, errors.New("el host debe usar https (http solo hacia localhost)")
		}
	}
	if cfg.Clave == "" || cfg.Estacion == "" {
		return nil, errors.New("faltan la clave y el id de la estación")
	}
	if cfg.Intervalo <= 0 {
		cfg.Intervalo = 30 * time.Second
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 15 * time.Second}
	}
	return &Cliente{cfg: cfg, svc: svc, alm: alm, log: log, intervalo: cfg.Intervalo, rechazadas: map[string]string{}, rechazosDir: map[string]string{}}, nil
}

// --- mensajes (ver contratos/sync-host.md) ---

type Resultado struct {
	OrdenID   string          `json:"orden_id"`
	Estado    string          `json:"estado"`
	Motivo    string          `json:"motivo,omitempty"`
	Antes     map[int]float64 `json:"antes,omitempty"`
	Despues   map[int]float64 `json:"despues,omitempty"`
	Recibida  time.Time       `json:"recibida"`
	Aplicada  *time.Time      `json:"aplicada,omitempty"`
	AtrasoSeg int             `json:"atraso_seg,omitempty"`
}

type Solicitud struct {
	Estacion     string          `json:"estacion"`
	Cursor       string          `json:"cursor"`
	Resultados   []Resultado     `json:"resultados"`
	Precios      map[int]float64 `json:"precios,omitempty"`
	FCCConectado bool            `json:"fcc_conectado"`
	HoraPOS      time.Time       `json:"hora_pos"`
	UltimoError  string          `json:"ultimo_error,omitempty"`
	// Rechazadas: órdenes que el POS no pudo aceptar (inválidas). Se reenvían en cada ciclo mientras el POS siga
	// encendido; el host las deduplica por id. Quedan además en el log del POS.
	Rechazadas []Rechazo `json:"rechazadas,omitempty"`
	// TurnosCerrados: turnos cuadrados en el POS que el host aún no confirmó (ack_turnos). Se reenvían en cada ciclo.
	TurnosCerrados []*almacen.Turno `json:"turnos_cerrados"`
	// TurnosAbiertos: los turnos en curso ahora mismo (estado completo en cada ciclo, no acumulativo).
	TurnosAbiertos []TurnoAbierto `json:"turnos_abiertos"`
	// Directorio de usuarios: solo se envía si el POS está en modo BOS.
	CatalogoPermisos int    `json:"catalogo_permisos,omitempty"`
	CursorPerfiles   string `json:"cursor_perfiles,omitempty"`
	CursorUsuarios   string `json:"cursor_usuarios,omitempty"`
	CursorTerminales string `json:"cursor_terminales,omitempty"`
	// Auditoria: eventos de acceso con id > ack_auditoria (el último que el host confirmó). Se reenvían hasta el ack.
	Auditoria          []acceso.EventoAcceso `json:"auditoria,omitempty"`
	DirectorioRechazos []acceso.RechazoBOS   `json:"directorio_rechazos,omitempty"`
	CambiosPIN         []acceso.CambioPIN    `json:"cambios_pin,omitempty"`
	// Terminales registradas en el POS con código (solo el hash de la clave) hasta el ack_terminales.
	TerminalesRegistradas []acceso.RegistroTerminal `json:"terminales_registradas,omitempty"`
}

type TurnoAbierto struct {
	ID       string    `json:"id"`
	Operador string    `json:"operador"`
	Abierto  time.Time `json:"abierto"`
	Caras    []int     `json:"caras"`
}

type Rechazo struct {
	OrdenID string `json:"orden_id"`
	Motivo  string `json:"motivo"`
}

type OrdenHost struct {
	ID        string               `json:"id"`
	AplicarEn *time.Time           `json:"aplicar_en,omitempty"`
	Items     []almacen.ItemPrecio `json:"items"`
	Por       string               `json:"por,omitempty"`
}

type Ack struct {
	OrdenID string `json:"orden_id"`
	Estado  string `json:"estado"`
}

type Respuesta struct {
	Cursor           string               `json:"cursor"`
	Ordenes          []OrdenHost          `json:"ordenes"`
	Cancelar         []string             `json:"cancelar"`
	Ack              []Ack                `json:"ack"`
	AckTurnos        []string             `json:"ack_turnos"`
	Perfiles         []acceso.PerfilBOS   `json:"perfiles"`
	Usuarios         []acceso.UsuarioBOS  `json:"usuarios"`
	CursorPerfiles   string               `json:"cursor_perfiles"`
	CursorUsuarios   string               `json:"cursor_usuarios"`
	AckPIN           []acceso.AckPIN      `json:"ack_pin"`
	AckTerminales    []acceso.AckTerminal `json:"ack_terminales"`
	Terminales       []acceso.TerminalBOS `json:"terminales"`
	CursorTerminales string               `json:"cursor_terminales"`
	AckAuditoria     int64                `json:"ack_auditoria"`
	IntervaloSeg     int                  `json:"intervalo_seg,omitempty"`
	HoraHost         time.Time            `json:"hora_host"`
}

// Ciclo hace una sincronización. Devuelve error si el host no respondió bien; no pierde nada: los resultados
// se reenvían hasta que el host los confirme y las órdenes se reciben de forma idempotente.
func (c *Cliente) Ciclo(ctx context.Context) error {
	cursor, err := c.alm.SyncGet(claveCursor)
	if err != nil {
		return err
	}
	pend, err := c.alm.ReportesPendientes(50)
	if err != nil {
		return err
	}
	sol := Solicitud{Estacion: c.cfg.Estacion, Cursor: cursor, Resultados: []Resultado{}, HoraPOS: time.Now().UTC(),
		FCCConectado: c.svc.Conectado(), UltimoError: c.ultimoErr}
	for id, m := range c.rechazadas {
		sol.Rechazadas = append(sol.Rechazadas, Rechazo{OrdenID: id, Motivo: m})
	}
	for _, o := range pend {
		sol.Resultados = append(sol.Resultados, Resultado{OrdenID: o.ID, Estado: o.Estado, Motivo: o.Motivo,
			Antes: o.Antes, Despues: o.Despues, Recibida: o.Recibida, Aplicada: o.Aplicada, AtrasoSeg: o.AtrasoSeg})
	}
	if ps, err := c.alm.Precios(); err == nil {
		sol.Precios = map[int]float64{}
		for _, p := range ps {
			sol.Precios[p.Producto] = p.Precio
		}
	}
	sol.TurnosCerrados, err = c.alm.TurnosParaSync(20)
	if err != nil {
		return err
	}
	sol.TurnosAbiertos = []TurnoAbierto{}
	ab, err := c.alm.TurnosAbiertos()
	if err != nil {
		return err
	}
	for _, t := range ab {
		sol.TurnosAbiertos = append(sol.TurnosAbiertos, TurnoAbierto{ID: t.ID, Operador: t.Operador, Abierto: t.Abierto, Caras: t.Caras})
	}
	var curP, curU, curT string
	if c.cfg.Directorio != nil {
		if curP, err = c.alm.SyncGet(claveCursorPerfiles); err != nil {
			return err
		}
		if curU, err = c.alm.SyncGet(claveCursorUsuarios); err != nil {
			return err
		}
		if curT, err = c.alm.SyncGet(claveCursorTerminales); err != nil {
			return err
		}
		var ackAud int64
		if v, e := c.alm.SyncGet(claveAckAuditoria); e != nil {
			return e
		} else {
			ackAud, _ = strconv.ParseInt(v, 10, 64)
		}
		if sol.Auditoria, err = c.cfg.Directorio.Auditoria(ackAud, loteAuditoria); err != nil {
			return err
		}
		sol.CatalogoPermisos, sol.CursorPerfiles, sol.CursorUsuarios, sol.CursorTerminales = catalogoPermisos, curP, curU, curT
		if sol.CambiosPIN, err = c.cfg.Directorio.CambiosPIN(); err != nil {
			return err
		}
		if sol.TerminalesRegistradas, err = c.cfg.Directorio.RegistrosPorSubir(); err != nil {
			return err
		}
		for id, m := range c.rechazosDir {
			sol.DirectorioRechazos = append(sol.DirectorioRechazos, acceso.RechazoBOS{ID: id, Motivo: m})
		}
	}
	cuerpo, _ := json.Marshal(sol)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.URL+"/v1/sync", bytes.NewReader(cuerpo))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.Clave)
	resp, err := c.cfg.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	datos, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("host respondió %d", resp.StatusCode)
	}
	var r Respuesta
	if err := json.Unmarshal(datos, &r); err != nil {
		return fmt.Errorf("respuesta del host: %w", err)
	}
	// Las órdenes se guardan antes de avanzar el cursor; repetir una es inofensivo (idempotente por id).
	for _, o := range r.Ordenes {
		if _, _, err := c.svc.RecibirOrden(servicio.PedidoOrden{ID: o.ID, Items: o.Items, AplicarEn: o.AplicarEn, Origen: "host", Por: "host"}); err != nil {
			if errors.Is(err, servicio.ErrOrden) {
				// Orden inválida: no se puede aplicar nunca. Se registra y se sigue; el host la verá sin ack.
				c.log.Error("orden del host rechazada", "orden", o.ID, "err", err)
				if len(c.rechazadas) < 100 {
					c.rechazadas[o.ID] = err.Error()
				}
				continue
			}
			return err
		}
	}
	for _, id := range r.Cancelar {
		if _, err := c.svc.CancelarOrden(id); err != nil && !errors.Is(err, servicio.ErrOrdenEstado) {
			c.log.Warn("cancelación del host", "orden", id, "err", err)
		}
	}
	for _, a := range r.Ack {
		if err := c.alm.MarcarReportado(a.OrdenID, a.Estado); err != nil {
			return err
		}
	}
	for _, id := range r.AckTurnos {
		if err := c.alm.MarcarTurnoSincronizado(id); err != nil {
			return err
		}
	}
	if c.cfg.Directorio != nil && r.AckAuditoria > 0 {
		// solo vale un ack de algo que se envió (no más allá del último evento de este lote)
		if n := len(sol.Auditoria); n > 0 && r.AckAuditoria <= sol.Auditoria[n-1].ID {
			if err := c.alm.SyncSet(claveAckAuditoria, strconv.FormatInt(r.AckAuditoria, 10)); err != nil {
				return err
			}
		}
	}
	if c.cfg.Directorio != nil && len(r.AckPIN) > 0 {
		if err := c.cfg.Directorio.AplicarAckPIN(r.AckPIN); err != nil {
			return err
		}
	}
	if c.cfg.Directorio != nil && len(r.AckTerminales) > 0 {
		if err := c.cfg.Directorio.AplicarAckTerminales(r.AckTerminales); err != nil {
			return err
		}
	}
	if c.cfg.Directorio != nil && (len(r.Terminales) > 0 || (r.CursorTerminales != "" && r.CursorTerminales != curT)) {
		res, err := c.cfg.Directorio.AplicarTerminales(r.Terminales)
		if err != nil {
			return err
		}
		for _, x := range res.Rechazadas {
			c.log.Error("terminales del BOS: rechazada", "id", x.ID, "motivo", x.Motivo)
			if len(c.rechazosDir) < 100 {
				c.rechazosDir[x.ID] = x.Motivo
			}
		}
		if r.CursorTerminales != "" && len(r.CursorTerminales) <= 64 {
			if err := c.alm.SyncSet(claveCursorTerminales, r.CursorTerminales); err != nil {
				return err
			}
		}
	}
	if c.cfg.Directorio != nil && (curP == "" || len(r.Perfiles) > 0 || len(r.Usuarios) > 0 || r.CursorPerfiles != curP || r.CursorUsuarios != curU) {
		// Se aplica antes de avanzar los cursores; repetirlo es inofensivo (idempotente por id/nombre + version).
		res, err := c.cfg.Directorio.AplicarDirectorio(r.Perfiles, r.Usuarios)
		if err != nil {
			return err
		}
		for _, x := range res.Rechazados {
			c.log.Error("directorio del BOS: rechazado", "id", x.ID, "motivo", x.Motivo)
			if len(c.rechazosDir) < 100 {
				c.rechazosDir[x.ID] = x.Motivo
			}
		}
		if r.CursorPerfiles != "" && len(r.CursorPerfiles) <= 64 && r.CursorPerfiles != curP {
			if err := c.alm.SyncSet(claveCursorPerfiles, r.CursorPerfiles); err != nil {
				return err
			}
		}
		if r.CursorUsuarios != "" && len(r.CursorUsuarios) <= 64 && r.CursorUsuarios != curU {
			if err := c.alm.SyncSet(claveCursorUsuarios, r.CursorUsuarios); err != nil {
				return err
			}
		}
	}
	if r.Cursor != "" && r.Cursor != cursor {
		if len(r.Cursor) <= 64 {
			if err := c.alm.SyncSet(claveCursor, r.Cursor); err != nil {
				return err
			}
		}
	}
	if r.IntervaloSeg >= 5 && r.IntervaloSeg <= 3600 {
		c.emu.Lock()
		c.intervalo = time.Duration(r.IntervaloSeg) * time.Second
		c.emu.Unlock()
	}
	if !r.HoraHost.IsZero() {
		if d := time.Since(r.HoraHost); d > time.Minute || d < -time.Minute {
			c.log.Warn("el reloj del POS difiere del host", "diferencia", d.Round(time.Second))
		}
	}
	return nil
}

// Ejecutar sincroniza en bucle hasta que se cancele el contexto. Tras un fallo espera más (hasta 5 min).
func (c *Cliente) Ejecutar(ctx context.Context) {
	for {
		err := c.Ciclo(ctx)
		c.emu.Lock()
		c.ultimoIntento = time.Now()
		if err == nil {
			c.ultimoOK = c.ultimoIntento
		}
		c.emu.Unlock()
		espera := c.intervalo // después del ciclo: el host puede haberlo cambiado
		if err != nil {
			c.emu.Lock()
			c.fallos++
			c.ultimoErr = err.Error()
			c.emu.Unlock()
			espera = min(c.intervalo<<min(c.fallos, 4), 5*time.Minute)
			if c.fallos == 1 || c.fallos%10 == 0 {
				c.log.Warn("sincronización con el host falló", "err", err, "fallos", c.fallos)
			}
		} else {
			if c.fallos > 0 {
				c.log.Info("sincronización con el host restablecida")
			}
			c.emu.Lock()
			c.fallos, c.ultimoErr = 0, ""
			c.emu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(espera):
		}
	}
}

// Estado es lo que el panel muestra de la sincronización con el host maestro.
type Estado struct {
	Activo             bool       `json:"activo"`
	Host               string     `json:"host,omitempty"` // solo el nombre del host, nunca la clave
	UltimoOK           *time.Time `json:"ultimo_ok,omitempty"`
	UltimoIntento      *time.Time `json:"ultimo_intento,omitempty"`
	Fallos             int        `json:"fallos"`
	UltimoError        string     `json:"ultimo_error,omitempty"`
	TurnosPendientes   int        `json:"turnos_pendientes"`
	ReportesPendientes int        `json:"reportes_pendientes"`
	IntervaloSeg       int        `json:"intervalo_seg"`
}

// Estado devuelve una foto de la sincronización; es seguro llamarla mientras corre Ejecutar.
func (c *Cliente) Estado() Estado {
	c.emu.Lock()
	e := Estado{Activo: true, Fallos: c.fallos, UltimoError: c.ultimoErr, IntervaloSeg: int(c.intervalo / time.Second)}
	if !c.ultimoOK.IsZero() {
		t := c.ultimoOK
		e.UltimoOK = &t
	}
	if !c.ultimoIntento.IsZero() {
		t := c.ultimoIntento
		e.UltimoIntento = &t
	}
	c.emu.Unlock()
	if u, err := url.Parse(c.cfg.URL); err == nil {
		e.Host = u.Host
	}
	if ts, err := c.alm.TurnosParaSync(1000); err == nil {
		e.TurnosPendientes = len(ts)
	}
	if rs, err := c.alm.ReportesPendientes(1000); err == nil {
		e.ReportesPendientes = len(rs)
	}
	return e
}
