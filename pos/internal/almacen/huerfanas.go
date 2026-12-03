package almacen

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

var (
	ErrYaResuelta     = errors.New("la transacción huérfana ya fue resuelta")
	ErrMotivoInvalido = errors.New("motivo no válido")
	ErrNotaCorta      = errors.New("explica brevemente la resolución (mínimo 3 caracteres)")
)

// Motivos con que un supervisor resuelve una huérfana.
var Motivos = []string{"calibracion", "cobrado_aparte", "error_operativo", "otro"}

// Huerfana es una transacción del Fusion sin venta dueña en el POS. Mientras no se resuelva, bloquea el cierre
// de turno de quien tenga esa cara.
type Huerfana struct {
	ID       int64      `json:"id"`
	Ts       time.Time  `json:"ts"`
	Cara     int        `json:"cara"`
	Seq      int        `json:"fcc_seq"`
	Token    string     `json:"token,omitempty"`
	Monto    float64    `json:"monto"`
	Volumen  float64    `json:"volumen"`
	Estado   string     `json:"estado_fusion"`
	Resuelta bool       `json:"resuelta"`
	Motivo   string     `json:"motivo,omitempty"`
	Nota     string     `json:"nota,omitempty"`
	Por      string     `json:"resuelta_por,omitempty"`
	En       *time.Time `json:"resuelta_en,omitempty"`
}

func migrarHuerfanas(db *sql.DB) error {
	for col, tipo := range map[string]string{
		"resuelta":     "INTEGER NOT NULL DEFAULT 0",
		"motivo":       "TEXT NOT NULL DEFAULT ''",
		"nota":         "TEXT NOT NULL DEFAULT ''",
		"resuelta_por": "TEXT NOT NULL DEFAULT ''",
		"resuelta_en":  "TEXT NOT NULL DEFAULT ''",
	} {
		if err := agregarColumna(db, "huerfanas", col, tipo); err != nil {
			return err
		}
	}
	return nil
}

// HuerfanasPendientes cuenta las no resueltas en todo el sistema.
func (a *Almacen) HuerfanasPendientes() (n int) {
	a.db.QueryRow(`SELECT COUNT(*) FROM huerfanas WHERE resuelta=0`).Scan(&n)
	return
}

// HuerfanasLista: estado "pendiente", "resuelta" o vacío (todas); las más recientes primero.
func (a *Almacen) HuerfanasLista(estado string, limite int) ([]*Huerfana, error) {
	if limite <= 0 || limite > 100 {
		limite = 50
	}
	q := `SELECT id,ts,cara,fcc_seq,COALESCE(token,''),COALESCE(monto,0),COALESCE(volumen,0),COALESCE(estado,''),resuelta,motivo,nota,resuelta_por,resuelta_en FROM huerfanas`
	switch estado {
	case "pendiente":
		q += ` WHERE resuelta=0`
	case "resuelta":
		q += ` WHERE resuelta=1`
	}
	rows, err := a.db.Query(q+` ORDER BY id DESC LIMIT ?`, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Huerfana{}
	for rows.Next() {
		var h Huerfana
		var ts, en string
		var res int
		if err := rows.Scan(&h.ID, &ts, &h.Cara, &h.Seq, &h.Token, &h.Monto, &h.Volumen, &h.Estado, &res, &h.Motivo, &h.Nota, &h.Por, &en); err != nil {
			return nil, err
		}
		h.Ts, _ = time.Parse(time.RFC3339Nano, ts)
		h.Resuelta = res == 1
		if en != "" {
			t, _ := time.Parse(time.RFC3339Nano, en)
			h.En = &t
		}
		out = append(out, &h)
	}
	return out, rows.Err()
}

// ResolverHuerfana deja constancia de quién la resolvió, con qué motivo y una nota. No toca el Fusion.
func (a *Almacen) ResolverHuerfana(id int64, motivo, nota, por string) error {
	ok := false
	for _, m := range Motivos {
		ok = ok || m == motivo
	}
	if !ok {
		return ErrMotivoInvalido
	}
	nota = strings.TrimSpace(nota)
	if len([]rune(nota)) < 3 || len(nota) > 500 {
		return ErrNotaCorta
	}
	res, err := a.db.Exec(`UPDATE huerfanas SET resuelta=1, motivo=?, nota=?, resuelta_por=?, resuelta_en=? WHERE id=? AND resuelta=0`, motivo, nota, por, ahora(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var existe int
		a.db.QueryRow(`SELECT COUNT(*) FROM huerfanas WHERE id=?`, id).Scan(&existe)
		if existe == 0 {
			return ErrNoExiste
		}
		return ErrYaResuelta
	}
	return nil
}
