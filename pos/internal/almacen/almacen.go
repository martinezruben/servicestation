// Package almacen guarda las ventas en SQLite (WAL, synchronous=FULL).
package almacen

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"estacion/pos/internal/venta"

	_ "modernc.org/sqlite"
)

var ErrCaraOcupada = errors.New("cara ocupada por otra venta")
var ErrNoExiste = errors.New("venta no existe")

type Venta struct {
	ID          string
	RequestID   string
	Cara        int
	Producto    int
	FormaPago   string
	MontoPedido float64
	Estado      venta.Estado
	Token       string
	FccSeq      int
	Manguera    int
	Monto       float64
	Volumen     float64
	Precio      float64
	LecturaIni  float64
	LecturaFin  float64
	Anomalia    string
	Snapshot    string
	Operador    string
	Terminal    string
	Creada      time.Time
	Actualizada time.Time
}

type Almacen struct {
	db            *sql.DB
	observar      func(*Venta)
	observarOrden func(*OrdenPrecio)
	// Tolerancia del cuadre por totalizador (volumen y monto); 0 = 0.01.
	Tolerancia float64
}

// Observar registra una función que se llama (sin candados internos) tras crear una venta o
// cambiar su estado. Debe llamarse antes de usar el almacén desde varias goroutines.
func (a *Almacen) Observar(f func(*Venta)) { a.observar = f }

func (a *Almacen) avisar(id string) {
	if a.observar == nil {
		return
	}
	if v, err := a.Obtener(id); err == nil {
		a.observar(v)
	}
}

const esquema = `
CREATE TABLE IF NOT EXISTS ventas(
  id TEXT PRIMARY KEY,
  request_id TEXT NOT NULL UNIQUE,
  cara INTEGER NOT NULL,
  producto INTEGER NOT NULL,
  forma_pago TEXT NOT NULL,
  monto_pedido REAL NOT NULL,
  estado TEXT NOT NULL,
  token TEXT NOT NULL UNIQUE,
  fcc_seq INTEGER NOT NULL DEFAULT 0,
  manguera INTEGER NOT NULL DEFAULT 0,
  monto REAL NOT NULL DEFAULT 0,
  volumen REAL NOT NULL DEFAULT 0,
  precio REAL NOT NULL DEFAULT 0,
  lectura_ini REAL NOT NULL DEFAULT 0,
  lectura_fin REAL NOT NULL DEFAULT 0,
  anomalia TEXT NOT NULL DEFAULT '',
  snapshot TEXT NOT NULL DEFAULT '',
  operador TEXT NOT NULL DEFAULT '',
  terminal TEXT NOT NULL DEFAULT '',
  creada TEXT NOT NULL,
  actualizada TEXT NOT NULL
);
DROP INDEX IF EXISTS ux_cara_activa; -- se recrea siempre: la lista de estados que ocupan cara cambió (CANCELANDO)
CREATE UNIQUE INDEX ux_cara_activa ON ventas(cara)
  WHERE estado IN ('CREADA','AUTORIZANDO','AUTORIZADA','CANCELANDO','ABIERTA','DESPACHANDO');
CREATE TABLE IF NOT EXISTS eventos(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  venta_id TEXT NOT NULL,
  ts TEXT NOT NULL,
  de TEXT NOT NULL,
  a TEXT NOT NULL,
  detalle TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS precios(
  producto INTEGER PRIMARY KEY,
  nombre TEXT NOT NULL,
  precio REAL NOT NULL,
  actualizado TEXT NOT NULL,
  por TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS ordenes_precio(
  id TEXT PRIMARY KEY,
  origen TEXT NOT NULL,
  por TEXT NOT NULL DEFAULT '',
  aplicar_en TEXT NOT NULL DEFAULT '',
  estado TEXT NOT NULL,
  items TEXT NOT NULL,
  antes TEXT NOT NULL DEFAULT '',
  despues TEXT NOT NULL DEFAULT '',
  intentos INTEGER NOT NULL DEFAULT 0,
  motivo TEXT NOT NULL DEFAULT '',
  recibida TEXT NOT NULL,
  enviada TEXT NOT NULL DEFAULT '',
  aplicada TEXT NOT NULL DEFAULT '',
  atraso_seg INTEGER NOT NULL DEFAULT 0,
  proximo TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS sync_kv(
  k TEXT PRIMARY KEY,
  v TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sync_reportes(
  orden_id TEXT NOT NULL,
  estado TEXT NOT NULL,
  ts TEXT NOT NULL,
  PRIMARY KEY(orden_id, estado)
);
CREATE TABLE IF NOT EXISTS huerfanas(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts TEXT NOT NULL,
  cara INTEGER, fcc_seq INTEGER, token TEXT, monto REAL, volumen REAL, estado TEXT,
  UNIQUE(cara, fcc_seq, token)
);
`

func Abrir(ruta string) (*Almacen, error) {
	db, err := sql.Open("sqlite", "file:"+ruta+"?_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // un solo escritor: evita bloqueos
	if _, err := db.Exec(esquema); err != nil {
		return nil, err
	}
	if err := migrarTurnos(db); err != nil {
		return nil, err
	}
	if err := migrarHuerfanas(db); err != nil {
		return nil, err
	}
	return &Almacen{db: db}, nil
}

func (a *Almacen) Cerrar() error { return a.db.Close() }

func ahora() string { return time.Now().UTC().Format(time.RFC3339Nano) }

const cols = `id,request_id,cara,producto,forma_pago,monto_pedido,estado,token,fcc_seq,manguera,monto,volumen,precio,lectura_ini,lectura_fin,anomalia,snapshot,operador,terminal,creada,actualizada`

type escaner interface{ Scan(...any) error }

func leer(r escaner) (*Venta, error) {
	var v Venta
	var e, c, u string
	if err := r.Scan(&v.ID, &v.RequestID, &v.Cara, &v.Producto, &v.FormaPago, &v.MontoPedido, &e, &v.Token, &v.FccSeq, &v.Manguera, &v.Monto, &v.Volumen, &v.Precio, &v.LecturaIni, &v.LecturaFin, &v.Anomalia, &v.Snapshot, &v.Operador, &v.Terminal, &c, &u); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNoExiste
		}
		return nil, err
	}
	v.Estado = venta.Estado(e)
	v.Creada, _ = time.Parse(time.RFC3339Nano, c)
	v.Actualizada, _ = time.Parse(time.RFC3339Nano, u)
	return &v, nil
}

// Crear inserta la venta reservando la cara. Si el request_id ya existe devuelve la existente (idempotencia).
func (a *Almacen) Crear(v *Venta) (*Venta, bool, error) {
	n := ahora()
	turno := ""
	if v.Operador != "" {
		if t, err := a.TurnoAbierto(v.Operador); err == nil {
			turno = t.ID
		} else if !errors.Is(err, ErrSinTurno) {
			return nil, false, err
		}
	}
	_, err := a.db.Exec(`INSERT INTO ventas(id,request_id,cara,producto,forma_pago,monto_pedido,estado,token,operador,terminal,turno_id,creada,actualizada) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ID, v.RequestID, v.Cara, v.Producto, v.FormaPago, v.MontoPedido, string(venta.Creada), v.Token, v.Operador, v.Terminal, turno, n, n)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "request_id") {
			ex, e2 := a.PorRequest(v.RequestID)
			return ex, true, e2
		}
		if strings.Contains(msg, "ux_cara_activa") || strings.Contains(msg, "ventas.cara") {
			return nil, false, ErrCaraOcupada
		}
		return nil, false, err
	}
	a.evento(v.ID, "", string(venta.Creada), "")
	r, err := a.Obtener(v.ID)
	if err == nil && a.observar != nil {
		a.observar(r)
	}
	return r, false, err
}

func (a *Almacen) evento(id, de, a2, det string) {
	a.db.Exec(`INSERT INTO eventos(venta_id,ts,de,a,detalle) VALUES(?,?,?,?,?)`, id, ahora(), de, a2, det)
}

func (a *Almacen) Obtener(id string) (*Venta, error) {
	return leer(a.db.QueryRow(`SELECT `+cols+` FROM ventas WHERE id=?`, id))
}
func (a *Almacen) PorRequest(rid string) (*Venta, error) {
	return leer(a.db.QueryRow(`SELECT `+cols+` FROM ventas WHERE request_id=?`, rid))
}
func (a *Almacen) PorToken(t string) (*Venta, error) {
	return leer(a.db.QueryRow(`SELECT `+cols+` FROM ventas WHERE token=?`, t))
}

// VentasActivas cuenta las ventas que hoy ocupan una cara.
func (a *Almacen) VentasActivas() (n int) {
	a.db.QueryRow(`SELECT COUNT(*) FROM ventas WHERE estado IN ('CREADA','AUTORIZANDO','AUTORIZADA','CANCELANDO','ABIERTA','DESPACHANDO')`).Scan(&n)
	return n
}

// ActivaDeCara devuelve la venta que ocupa la cara, si existe.
func (a *Almacen) ActivaDeCara(cara int) (*Venta, error) {
	return leer(a.db.QueryRow(`SELECT `+cols+` FROM ventas WHERE cara=? AND estado IN ('CREADA','AUTORIZANDO','AUTORIZADA','CANCELANDO','ABIERTA','DESPACHANDO')`, cara))
}

// Transicion cambia el estado validando la máquina de estados y registra el evento.
func (a *Almacen) Transicion(id string, a2 venta.Estado, detalle string, campos map[string]any) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var de string
	if err := tx.QueryRow(`SELECT estado FROM ventas WHERE id=?`, id).Scan(&de); err != nil {
		return ErrNoExiste
	}
	if de != string(a2) && !venta.Permitida(venta.Estado(de), a2) {
		return venta.ErrTransicion{De: venta.Estado(de), A: a2}
	}
	set := []string{"estado=?", "actualizada=?"}
	args := []any{string(a2), ahora()}
	for k, v := range campos {
		set = append(set, k+"=?")
		args = append(args, v)
	}
	args = append(args, id)
	if _, err := tx.Exec(`UPDATE ventas SET `+strings.Join(set, ",")+` WHERE id=?`, args...); err != nil {
		return err
	}
	tx.Exec(`INSERT INTO eventos(venta_id,ts,de,a,detalle) VALUES(?,?,?,?,?)`, id, ahora(), de, string(a2), detalle)
	if err := tx.Commit(); err != nil {
		return err
	}
	if de != string(a2) {
		a.avisar(id)
	}
	return nil
}

// Precio de lista de un producto (el del POS; el surtidor cobra el del Fusion).
type Precio struct {
	Producto    int       `json:"producto"`
	Nombre      string    `json:"nombre"`
	Precio      float64   `json:"precio"`
	Actualizado time.Time `json:"actualizado"`
	Por         string    `json:"por,omitempty"`
}

func (a *Almacen) FijarPrecio(producto int, nombre string, precio float64, por string) error {
	_, err := a.db.Exec(`INSERT INTO precios(producto,nombre,precio,actualizado,por) VALUES(?,?,?,?,?)
		ON CONFLICT(producto) DO UPDATE SET nombre=excluded.nombre, precio=excluded.precio, actualizado=excluded.actualizado, por=excluded.por`,
		producto, nombre, precio, ahora(), por)
	return err
}

func (a *Almacen) Precios() ([]Precio, error) {
	rows, err := a.db.Query(`SELECT producto,nombre,precio,actualizado,por FROM precios ORDER BY producto`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Precio{}
	for rows.Next() {
		var p Precio
		var ts string
		if err := rows.Scan(&p.Producto, &p.Nombre, &p.Precio, &ts, &p.Por); err != nil {
			return nil, err
		}
		p.Actualizado, _ = time.Parse(time.RFC3339Nano, ts)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Filtro de Listar. Campos en cero = sin filtrar.
type Filtro struct {
	Operador string
	Estado   venta.Estado
	Cara     int
	Limite   int // por defecto 20, máximo 100
}

// Listar devuelve las ventas más recientes primero.
func (a *Almacen) Listar(f Filtro) ([]*Venta, error) {
	q := `SELECT ` + cols + ` FROM ventas WHERE 1=1`
	var args []any
	if f.Operador != "" {
		q += ` AND operador=?`
		args = append(args, f.Operador)
	}
	if f.Estado != "" {
		q += ` AND estado=?`
		args = append(args, string(f.Estado))
	}
	if f.Cara != 0 {
		q += ` AND cara=?`
		args = append(args, f.Cara)
	}
	if f.Limite <= 0 {
		f.Limite = 20
	}
	if f.Limite > 100 {
		f.Limite = 100
	}
	q += ` ORDER BY creada DESC, rowid DESC LIMIT ?`
	args = append(args, f.Limite)
	rows, err := a.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Venta{}
	for rows.Next() {
		v, err := leer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (a *Almacen) Huerfana(cara, seq int, token string, monto, vol float64, estado string) {
	a.db.Exec(`INSERT OR IGNORE INTO huerfanas(ts,cara,fcc_seq,token,monto,volumen,estado) VALUES(?,?,?,?,?,?,?)`, ahora(), cara, seq, token, monto, vol, estado)
}

func (a *Almacen) Huerfanas() (n int) {
	a.db.QueryRow(`SELECT COUNT(*) FROM huerfanas`).Scan(&n)
	return
}

func (a *Almacen) Eventos(id string) (out []string) {
	rows, err := a.db.Query(`SELECT de||'>'||a FROM eventos WHERE venta_id=? ORDER BY id`, id)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return
}

// Pendientes devuelve las ventas que aún no llegaron a un estado final.
func (a *Almacen) Pendientes() ([]*Venta, error) {
	rows, err := a.db.Query(`SELECT ` + cols + ` FROM ventas WHERE estado IN ('CREADA','AUTORIZANDO','AUTORIZADA','CANCELANDO','ABIERTA','DESPACHANDO','COLGADA','COBRANDO') ORDER BY creada`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Venta
	for rows.Next() {
		v, err := leer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Cerradas de una cara con transacción aún en el Fusion no se listan aquí; ver reconciliación.
func (a *Almacen) PorSeq(cara, seq int) (*Venta, error) {
	return leer(a.db.QueryRow(`SELECT `+cols+` FROM ventas WHERE cara=? AND fcc_seq=? ORDER BY creada DESC LIMIT 1`, cara, seq))
}

// DB expone la conexión para paquetes que comparten la misma base (acceso).
func (a *Almacen) DB() *sql.DB { return a.db }

// --- Órdenes de cambio de precio (host → POS → Fusion) ---

const (
	OrdRecibida   = "RECIBIDA"
	OrdProgramada = "PROGRAMADA"
	OrdEnviando   = "ENVIANDO"
	OrdAplicada   = "APLICADA"
	OrdFallida    = "FALLIDA"
	OrdCancelada  = "CANCELADA"
)

var ErrTransicionOrden = errors.New("la orden de precio no está en un estado que permita esto")

type ItemPrecio struct {
	Producto int     `json:"producto"`
	Nombre   string  `json:"nombre,omitempty"`
	Precio   float64 `json:"precio"`
}

// OrdenPrecio es un cambio de precios pedido por el host o por un usuario de la estación.
// AplicarEn nil = inmediato (en cuanto el POS la recibe).
type OrdenPrecio struct {
	ID        string          `json:"id"`
	Origen    string          `json:"origen"` // host | local
	Por       string          `json:"por,omitempty"`
	AplicarEn *time.Time      `json:"aplicar_en,omitempty"`
	Estado    string          `json:"estado"`
	Items     []ItemPrecio    `json:"items"`
	Antes     map[int]float64 `json:"antes,omitempty"`   // lectura del Fusion antes de cambiar
	Despues   map[int]float64 `json:"despues,omitempty"` // lectura del Fusion tras cambiar
	Intentos  int             `json:"intentos"`
	Motivo    string          `json:"motivo,omitempty"`
	Recibida  time.Time       `json:"recibida"`
	Enviada   *time.Time      `json:"enviada,omitempty"`
	Aplicada  *time.Time      `json:"aplicada,omitempty"`
	AtrasoSeg int             `json:"atraso_seg,omitempty"` // cuánto después de su hora se aplicó
	Proximo   time.Time       `json:"-"`                    // no reintentar antes de
}

// Efectiva es la hora que ordena la cola: la programada, o la de recepción si es inmediata.
func (o *OrdenPrecio) Efectiva() time.Time {
	if o.AplicarEn != nil {
		return *o.AplicarEn
	}
	return o.Recibida
}

func tsOpc(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	return &t
}

func fmtOpc(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

const colsOrden = `id,origen,por,aplicar_en,estado,items,antes,despues,intentos,motivo,recibida,enviada,aplicada,atraso_seg,proximo`

func leerOrden(r escaner) (*OrdenPrecio, error) {
	var o OrdenPrecio
	var ap, items, antes, desp, rec, env, apl, prox string
	if err := r.Scan(&o.ID, &o.Origen, &o.Por, &ap, &o.Estado, &items, &antes, &desp, &o.Intentos, &o.Motivo, &rec, &env, &apl, &o.AtrasoSeg, &prox); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNoExiste
		}
		return nil, err
	}
	o.AplicarEn = tsOpc(ap)
	o.Enviada, o.Aplicada = tsOpc(env), tsOpc(apl)
	o.Recibida, _ = time.Parse(time.RFC3339Nano, rec)
	if t := tsOpc(prox); t != nil {
		o.Proximo = *t
	}
	json.Unmarshal([]byte(items), &o.Items)
	if antes != "" {
		json.Unmarshal([]byte(antes), &o.Antes)
	}
	if desp != "" {
		json.Unmarshal([]byte(desp), &o.Despues)
	}
	return &o, nil
}

// ObservarOrden avisa tras crear una orden o cambiar su estado.
func (a *Almacen) ObservarOrden(f func(*OrdenPrecio)) { a.observarOrden = f }

func (a *Almacen) avisarOrden(id string) {
	if a.observarOrden == nil {
		return
	}
	if o, err := a.Orden(id); err == nil {
		a.observarOrden(o)
	}
}

// CrearOrden guarda la orden. Si el id ya existe devuelve la existente (idempotencia) y existia=true.
func (a *Almacen) CrearOrden(o *OrdenPrecio) (*OrdenPrecio, bool, error) {
	items, _ := json.Marshal(o.Items)
	_, err := a.db.Exec(`INSERT INTO ordenes_precio(id,origen,por,aplicar_en,estado,items,recibida) VALUES(?,?,?,?,?,?,?)`,
		o.ID, o.Origen, o.Por, fmtOpc(o.AplicarEn), OrdRecibida, string(items), ahora())
	if err != nil {
		if strings.Contains(err.Error(), "ordenes_precio.id") || strings.Contains(err.Error(), "PRIMARY") {
			ex, e2 := a.Orden(o.ID)
			return ex, true, e2
		}
		return nil, false, err
	}
	a.avisarOrden(o.ID)
	r, err := a.Orden(o.ID)
	return r, false, err
}

func (a *Almacen) Orden(id string) (*OrdenPrecio, error) {
	return leerOrden(a.db.QueryRow(`SELECT `+colsOrden+` FROM ordenes_precio WHERE id=?`, id))
}

// Ordenes lista las más recientes primero; estado vacío = todas. Máximo 100.
func (a *Almacen) Ordenes(estado string, limite int) ([]*OrdenPrecio, error) {
	if limite <= 0 || limite > 100 {
		limite = 50
	}
	q := `SELECT ` + colsOrden + ` FROM ordenes_precio`
	var args []any
	if estado != "" {
		q += ` WHERE estado=?`
		args = append(args, estado)
	}
	q += ` ORDER BY recibida DESC, rowid DESC LIMIT ?`
	args = append(args, limite)
	return a.consultarOrdenes(q, args...)
}

// OrdenesPendientes devuelve las que aún no terminan, en el orden en que deben aplicarse.
func (a *Almacen) OrdenesPendientes() ([]*OrdenPrecio, error) {
	out, err := a.consultarOrdenes(`SELECT ` + colsOrden + ` FROM ordenes_precio WHERE estado IN ('RECIBIDA','PROGRAMADA','ENVIANDO')`)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Efectiva().Equal(out[j].Efectiva()) {
			return out[i].Efectiva().Before(out[j].Efectiva())
		}
		return out[i].Recibida.Before(out[j].Recibida)
	})
	return out, nil
}

func (a *Almacen) consultarOrdenes(q string, args ...any) ([]*OrdenPrecio, error) {
	rows, err := a.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*OrdenPrecio{}
	for rows.Next() {
		o, err := leerOrden(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ActualizarOrden cambia el estado solo si la orden está hoy en uno de los estados `desde`
// (así una cancelación y la aplicación no se pisan). campos son columnas a escribir.
func (a *Almacen) ActualizarOrden(id string, desde []string, hacia string, campos map[string]any) error {
	set := []string{"estado=?"}
	args := []any{hacia}
	for k, v := range campos {
		set = append(set, k+"=?")
		args = append(args, v)
	}
	marcas := strings.TrimSuffix(strings.Repeat("?,", len(desde)), ",")
	args = append(args, id)
	for _, d := range desde {
		args = append(args, d)
	}
	r, err := a.db.Exec(`UPDATE ordenes_precio SET `+strings.Join(set, ",")+` WHERE id=? AND estado IN (`+marcas+`)`, args...)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		if _, err := a.Orden(id); err != nil {
			return err
		}
		return ErrTransicionOrden
	}
	a.avisarOrden(id)
	return nil
}
