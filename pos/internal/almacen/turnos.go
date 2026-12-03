package almacen

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
)

var (
	ErrSinTurno       = errors.New("el operador no tiene turno abierto")
	ErrTurnoPendiente = errors.New("hay ventas sin terminar: cóbralas o cancélalas antes de cerrar el turno")
	ErrTurnoCerrado   = errors.New("el turno ya está cerrado")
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

// TurnoDe devuelve el turno abierto del operador; si no tiene, abre uno.
func (a *Almacen) TurnoDe(operador, terminal string) (*Turno, error) {
	if t, err := a.TurnoAbierto(operador); err == nil {
		return t, nil
	} else if !errors.Is(err, ErrSinTurno) {
		return nil, err
	}
	_, err := a.db.Exec(`INSERT INTO turnos(id,operador,terminal,estado,abierto) VALUES(?,?,?,?,?)`, idTurno(), operador, terminal, TurnoAbierto, ahora())
	if err != nil && !strings.Contains(err.Error(), "UNIQUE") { // otro hilo lo abrió primero: se usa ese
		return nil, err
	}
	return a.TurnoAbierto(operador)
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
		t.Ventas, t.Canceladas, t.Total, t.PorPago, t.EfectivoEsperado = r.Ventas, r.Canceladas, r.Total, r.PorPago, r.EfectivoEsperado
	} else if err := a.resumir(&t); err != nil {
		return nil, err
	}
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
	t.Ventas, t.Canceladas, t.Total = 0, 0, 0
	rows, err := a.db.Query(`SELECT estado, forma_pago, COUNT(*), COALESCE(SUM(monto),0) FROM ventas WHERE turno_id=? GROUP BY estado, forma_pago`, t.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var est, fp string
		var n int
		var m float64
		if err := rows.Scan(&est, &fp, &n, &m); err != nil {
			return err
		}
		switch est {
		case "CERRADA":
			t.Ventas += n
			t.Total += m
			t.PorPago[fp] += m
		case "CANCELADA", "FALLIDA":
			t.Canceladas += n
		}
	}
	for k, v := range t.PorPago {
		t.PorPago[k] = redondear(v)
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
	b, _ := json.Marshal(cuadre{t.Ventas, t.Canceladas, t.Total, t.PorPago, t.EfectivoEsperado})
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
