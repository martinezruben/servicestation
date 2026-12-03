package almacen

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"time"
)

var (
	ErrSinTurno        = errors.New("el operador no tiene turno abierto")
	ErrTurnoPendiente  = errors.New("hay ventas sin terminar: cóbralas o cancélalas antes de cerrar el turno")
	ErrTurnoCerrado    = errors.New("el turno ya está cerrado")
	ErrTurnoRequerido  = errors.New("abre tu turno e indica tus surtidores antes de vender")
	ErrTurnoAbierto    = errors.New("ya tienes un turno abierto")
	ErrCarasInvalidas  = errors.New("indica al menos un surtidor (cara) válido, entre 1 y 99")
	ErrCaraNoAsignada  = errors.New("ese surtidor no está asignado a tu turno")
	ErrCaraEnOtroTurno = errors.New("un surtidor ya está asignado al turno abierto de otro operador")
	ErrCaraConVentas   = errors.New("no puedes quitar un surtidor con ventas sin terminar en tu turno")
)

const (
	TurnoAbierto = "ABIERTO"
	TurnoCerrado = "CERRADO"
)

// Turno es el período de un operador entre su primera venta y su cierre. Un operador tiene a lo sumo uno abierto.
// Se abre solo con la primera venta; el cierre cuadra el efectivo contado contra las ventas cobradas en efectivo.
type Turno struct {
	ID               string             `json:"id"`
	Operador         string             `json:"operador"`
	Terminal         string             `json:"terminal"`
	Estado           string             `json:"estado"`
	Abierto          time.Time          `json:"abierto"`
	Cerrado          *time.Time         `json:"cerrado,omitempty"`
	Caras            []int              `json:"caras"`      // surtidores que atiende en este turno
	PorCara          map[string]float64 `json:"por_cara"`   // total CERRADA por cara (incluye caras que ya dejó)
	Ventas           int                `json:"ventas"`     // ventas CERRADA del turno
	Canceladas       int                `json:"canceladas"` // CANCELADA o FALLIDA
	Total            float64            `json:"total"`      // suma de las CERRADA
	PorPago          map[string]float64 `json:"por_pago"`   // total CERRADA por forma de pago
	EfectivoEsperado float64            `json:"efectivo_esperado"`
	EfectivoContado  *float64           `json:"efectivo_contado,omitempty"` // solo al cerrar
	Diferencia       *float64           `json:"diferencia,omitempty"`       // contado − esperado (negativo = faltante)
}

type cuadre struct {
	Ventas, Canceladas int
	Total              float64
	PorPago            map[string]float64
	PorCara            map[string]float64
	EfectivoEsperado   float64
}

func migrarTurnos(db *sql.DB) error {
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS turnos(
  id TEXT PRIMARY KEY,
  operador TEXT NOT NULL,
  terminal TEXT NOT NULL DEFAULT '',
  estado TEXT NOT NULL,
  abierto TEXT NOT NULL,
  cerrado TEXT NOT NULL DEFAULT '',
  resumen TEXT NOT NULL DEFAULT '',
  efectivo_contado REAL
);
CREATE TABLE IF NOT EXISTS turno_caras(
  turno_id TEXT NOT NULL,
  cara INTEGER NOT NULL,
  activa INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY(turno_id, cara)
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_turno_abierto ON turnos(operador) WHERE estado='ABIERTO';`); err != nil {
		return err
	}
	rows, err := db.Query(`PRAGMA table_info(ventas)`)
	if err != nil {
		return err
	}
	tiene := false
	for rows.Next() {
		var cid, nn, pk int
		var nombre, tipo string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &nombre, &tipo, &nn, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if nombre == "turno_id" {
			tiene = true
		}
	}
	rows.Close()
	if !tiene { // bases anteriores a los turnos: sus ventas quedan sin turno
		if _, err := db.Exec(`ALTER TABLE ventas ADD COLUMN turno_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS ix_ventas_turno ON ventas(turno_id)`)
	return err
}

func idTurno() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func normalizarCaras(caras []int) ([]int, error) {
	vistas := map[int]bool{}
	out := []int{}
	for _, c := range caras {
		if c < 1 || c > 99 {
			return nil, ErrCarasInvalidas
		}
		if !vistas[c] {
			vistas[c] = true
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, ErrCarasInvalidas
	}
	sort.Ints(out)
	return out, nil
}

// caraTomada dice si otro turno abierto (distinto de excepto) tiene la cara asignada.
func caraTomada(tx *sql.Tx, cara int, excepto string) (bool, error) {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM turno_caras c JOIN turnos t ON t.id=c.turno_id
		WHERE c.cara=? AND c.activa=1 AND t.estado='ABIERTO' AND t.id<>?`, cara, excepto).Scan(&n)
	return n > 0, err
}

// AbrirTurno abre el turno del operador con los surtidores que va a atender. Una cara no puede estar
// a la vez en los turnos abiertos de dos operadores.
func (a *Almacen) AbrirTurno(operador, terminal string, caras []int) (*Turno, error) {
	caras, err := normalizarCaras(caras)
	if err != nil {
		return nil, err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM turnos WHERE operador=? AND estado='ABIERTO'`, operador).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrTurnoAbierto
	}
	for _, c := range caras {
		if ocupada, err := caraTomada(tx, c, ""); err != nil {
			return nil, err
		} else if ocupada {
			return nil, ErrCaraEnOtroTurno
		}
	}
	id := idTurno()
	if _, err := tx.Exec(`INSERT INTO turnos(id,operador,terminal,estado,abierto) VALUES(?,?,?,?,?)`, id, operador, terminal, TurnoAbierto, ahora()); err != nil {
		return nil, err
	}
	for _, c := range caras {
		if _, err := tx.Exec(`INSERT INTO turno_caras(turno_id,cara) VALUES(?,?)`, id, c); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return a.Turno(id)
}

// CambiarCaras reemplaza los surtidores del turno abierto. No deja quitar uno con ventas sin terminar.
func (a *Almacen) CambiarCaras(operador string, caras []int) (*Turno, error) {
	caras, err := normalizarCaras(caras)
	if err != nil {
		return nil, err
	}
	t, err := a.TurnoAbierto(operador)
	if err != nil {
		return nil, err
	}
	nuevas := map[int]bool{}
	for _, c := range caras {
		nuevas[c] = true
	}
	tx, err := a.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, c := range t.Caras {
		if nuevas[c] {
			continue
		}
		var pend int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM ventas WHERE turno_id=? AND cara=? AND estado NOT IN ('CERRADA','CANCELADA','FALLIDA')`, t.ID, c).Scan(&pend); err != nil {
			return nil, err
		}
		if pend > 0 {
			return nil, ErrCaraConVentas
		}
	}
	for _, c := range caras {
		if ocupada, err := caraTomada(tx, c, t.ID); err != nil {
			return nil, err
		} else if ocupada {
			return nil, ErrCaraEnOtroTurno
		}
	}
	if _, err := tx.Exec(`UPDATE turno_caras SET activa=0 WHERE turno_id=?`, t.ID); err != nil {
		return nil, err
	}
	for _, c := range caras {
		if _, err := tx.Exec(`INSERT INTO turno_caras(turno_id,cara,activa) VALUES(?,?,1) ON CONFLICT(turno_id,cara) DO UPDATE SET activa=1`, t.ID, c); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return a.Turno(t.ID)
}

// PuedeVender exige turno abierto y la cara asignada a él.
func (a *Almacen) PuedeVender(operador string, cara int) error {
	t, err := a.TurnoAbierto(operador)
	if errors.Is(err, ErrSinTurno) {
		return ErrTurnoRequerido
	}
	if err != nil {
		return err
	}
	for _, c := range t.Caras {
		if c == cara {
			return nil
		}
	}
	return ErrCaraNoAsignada
}

func (a *Almacen) TurnoAbierto(operador string) (*Turno, error) {
	return a.turnoDonde(`operador=? AND estado='ABIERTO'`, operador)
}

func (a *Almacen) Turno(id string) (*Turno, error) {
	t, err := a.turnoDonde(`id=?`, id)
	if errors.Is(err, ErrSinTurno) {
		return nil, ErrNoExiste
	}
	return t, err
}

func (a *Almacen) turnoDonde(cond string, args ...any) (*Turno, error) {
	var t Turno
	var ab, ce, resumen string
	var cont sql.NullFloat64
	err := a.db.QueryRow(`SELECT id,operador,terminal,estado,abierto,cerrado,resumen,efectivo_contado FROM turnos WHERE `+cond, args...).
		Scan(&t.ID, &t.Operador, &t.Terminal, &t.Estado, &ab, &ce, &resumen, &cont)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSinTurno
	}
	if err != nil {
		return nil, err
	}
	t.Abierto, _ = time.Parse(time.RFC3339Nano, ab)
	if ce != "" {
		c, _ := time.Parse(time.RFC3339Nano, ce)
		t.Cerrado = &c
	}
	if t.Estado == TurnoCerrado && resumen != "" {
		var r cuadre
		json.Unmarshal([]byte(resumen), &r) // el cierre congela el cuadre
		t.Ventas, t.Canceladas, t.Total, t.PorPago, t.PorCara, t.EfectivoEsperado = r.Ventas, r.Canceladas, r.Total, r.PorPago, r.PorCara, r.EfectivoEsperado
	} else if err := a.resumir(&t); err != nil {
		return nil, err
	}
	rc, err := a.db.Query(`SELECT cara FROM turno_caras WHERE turno_id=? AND activa=1 ORDER BY cara`, t.ID)
	if err != nil {
		return nil, err
	}
	t.Caras = []int{}
	for rc.Next() {
		var n int
		rc.Scan(&n)
		t.Caras = append(t.Caras, n)
	}
	rc.Close()
	if cont.Valid {
		v := cont.Float64
		t.EfectivoContado = &v
		d := redondear(v - t.EfectivoEsperado)
		t.Diferencia = &d
	}
	return &t, nil
}

func redondear(x float64) float64 { return math.Round(x*100) / 100 }

// resumir calcula el cuadre en vivo con las ventas del turno.
func (a *Almacen) resumir(t *Turno) error {
	t.PorPago = map[string]float64{}
	t.PorCara = map[string]float64{}
	t.Ventas, t.Canceladas, t.Total = 0, 0, 0
	rows, err := a.db.Query(`SELECT estado, forma_pago, cara, COUNT(*), COALESCE(SUM(monto),0) FROM ventas WHERE turno_id=? GROUP BY estado, forma_pago, cara`, t.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var est, fp string
		var cara, n int
		var m float64
		if err := rows.Scan(&est, &fp, &cara, &n, &m); err != nil {
			return err
		}
		switch est {
		case "CERRADA":
			t.Ventas += n
			t.Total += m
			t.PorPago[fp] += m
			t.PorCara[strconv.Itoa(cara)] += m
		case "CANCELADA", "FALLIDA":
			t.Canceladas += n
		}
	}
	for k, v := range t.PorPago {
		t.PorPago[k] = redondear(v)
	}
	for k, v := range t.PorCara {
		t.PorCara[k] = redondear(v)
	}
	t.Total = redondear(t.Total)
	t.EfectivoEsperado = t.PorPago["efectivo"]
	return rows.Err()
}

// CerrarTurno congela el cuadre del turno abierto del operador. Falla si quedan ventas sin terminar.
func (a *Almacen) CerrarTurno(operador string, efectivoContado float64) (*Turno, error) {
	t, err := a.TurnoAbierto(operador)
	if err != nil {
		return nil, err
	}
	var pend int
	if err := a.db.QueryRow(`SELECT COUNT(*) FROM ventas WHERE turno_id=? AND estado NOT IN ('CERRADA','CANCELADA','FALLIDA')`, t.ID).Scan(&pend); err != nil {
		return nil, err
	}
	if pend > 0 {
		return nil, ErrTurnoPendiente
	}
	b, _ := json.Marshal(cuadre{t.Ventas, t.Canceladas, t.Total, t.PorPago, t.PorCara, t.EfectivoEsperado})
	res, err := a.db.Exec(`UPDATE turnos SET estado='CERRADO', cerrado=?, resumen=?, efectivo_contado=? WHERE id=? AND estado='ABIERTO'`,
		ahora(), string(b), efectivoContado, t.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrTurnoCerrado
	}
	return a.Turno(t.ID)
}

// Turnos lista los más recientes primero; operador vacío = todos.
func (a *Almacen) Turnos(operador string, limite int) ([]*Turno, error) {
	if limite <= 0 || limite > 100 {
		limite = 20
	}
	q, args := `SELECT id FROM turnos`, []any{}
	if operador != "" {
		q += ` WHERE operador=?`
		args = append(args, operador)
	}
	rows, err := a.db.Query(q+` ORDER BY abierto DESC, rowid DESC LIMIT ?`, append(args, limite)...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	out := []*Turno{}
	for _, id := range ids {
		t, err := a.Turno(id)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}
