package acceso

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// TerminalBOS: terminal (dispositivo de pista/caja/panel) registrada en el BOS. El BOS genera la clave, la muestra
// una sola vez y envía solo su hash (sha256 en hexadecimal, el mismo que guarda el POS). Los fallos y el bloqueo por
// intentos son locales y no se tocan al actualizar.
type TerminalBOS struct {
	ID        string `json:"id"`
	Nombre    string `json:"nombre"`
	Tipo      string `json:"tipo"`
	Activa    bool   `json:"activa"`
	ClaveHash string `json:"clave_hash"`
	Version   int    `json:"version"`
}

// ResultadoTerminales resume una aplicación de terminales del BOS.
type ResultadoTerminales struct {
	Terminales int // aplicadas (las repetidas o más viejas no cuentan)
	Rechazadas []RechazoBOS
}

var reHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// AplicarTerminales aplica las terminales que bajan del BOS (idempotente por id + version). En la primera
// aplicación se desactivan las terminales locales previas y se cierran sus sesiones: no debe quedar un dispositivo
// con clave fuera del BOS. Una terminal desactivada, o con clave nueva, pierde sus sesiones de inmediato.
func (s *Servicio) AplicarTerminales(ts []TerminalBOS) (ResultadoTerminales, error) {
	var res ResultadoTerminales
	if err := s.tx(func(tx *sql.Tx) error {
		var v string
		err := tx.QueryRow(`SELECT valor FROM config_acceso WHERE clave='terminales_bos'`).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err := tx.Exec(`UPDATE sesiones SET cerrada=? WHERE cerrada='' AND terminal_id IN (SELECT id FROM terminales WHERE origen='local')`, s.ts()); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE terminales SET activa=0 WHERE origen='local' AND activa=1`); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO config_acceso(clave,valor) VALUES('terminales_bos',?)`, s.ts()); err != nil {
				return err
			}
			return s.audit(tx, "", "", "bos", "TERMINALES_BOS_ACTIVADAS", "terminales locales desactivadas")
		}
		return err
	}); err != nil {
		return res, err
	}
	for _, t := range ts {
		ok, motivo, err := s.aplicarTerminal(t)
		if err != nil {
			return res, err
		}
		if motivo != "" {
			res.Rechazadas = append(res.Rechazadas, RechazoBOS{t.ID, motivo})
		}
		if ok {
			res.Terminales++
		}
	}
	return res, nil
}

func (s *Servicio) aplicarTerminal(t TerminalBOS) (aplicada bool, motivo string, err error) {
	nombre := strings.TrimSpace(t.Nombre)
	if t.ID == "" || len([]rune(nombre)) < 2 || len([]rune(nombre)) > 60 || !tiposTerminal[t.Tipo] || t.Version < 1 || !reHash.MatchString(t.ClaveHash) {
		return false, "terminal inválida", nil
	}
	err = s.tx(func(tx *sql.Tx) error {
		var ver int
		var hash string
		e := tx.QueryRow(`SELECT version,clave_hash FROM terminales WHERE id=?`, t.ID).Scan(&ver, &hash)
		existe := e == nil
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if existe && t.Version <= ver {
			return nil
		}
		act := 0
		if t.Activa {
			act = 1
		}
		cerrar := existe && (!t.Activa || t.ClaveHash != hash)
		if existe {
			_, e = tx.Exec(`UPDATE terminales SET nombre=?,tipo=?,activa=?,clave_hash=?,version=?,origen='bos' WHERE id=?`,
				nombre, t.Tipo, act, t.ClaveHash, t.Version, t.ID)
		} else {
			_, e = tx.Exec(`INSERT INTO terminales(id,nombre,tipo,clave_hash,activa,version,origen,creada) VALUES(?,?,?,?,?,?,'bos',?)`,
				t.ID, nombre, t.Tipo, t.ClaveHash, act, t.Version, s.ts())
		}
		if e != nil {
			if strings.Contains(e.Error(), "UNIQUE") {
				motivo = "clave repetida con otra terminal"
				return errRevertir
			}
			return e
		}
		if cerrar {
			if e := s.cerrarSesionesDe(tx, "terminal_id", t.ID, ""); e != nil {
				return e
			}
		}
		aplicada = true
		return s.audit(tx, t.ID, "", "bos", "TERMINAL_BOS", fmt.Sprintf("v%d activa=%v", t.Version, t.Activa))
	})
	if errors.Is(err, errRevertir) {
		return false, motivo, nil
	}
	return aplicada, motivo, err
}

// migrarTerminales agrega a `terminales` origen (local|bos) y version.
func migrarTerminales(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(terminales)`)
	if err != nil {
		return err
	}
	tiene := map[string]bool{}
	for rows.Next() {
		var cid, nn, pk int
		var nombre, t string
		var d sql.NullString
		if err := rows.Scan(&cid, &nombre, &t, &nn, &d, &pk); err != nil {
			rows.Close()
			return err
		}
		tiene[nombre] = true
	}
	rows.Close()
	for _, c := range []struct{ n, def string }{{"origen", "TEXT NOT NULL DEFAULT 'local'"}, {"version", "INTEGER NOT NULL DEFAULT 0"}} {
		if !tiene[c.n] {
			if _, err := db.Exec(`ALTER TABLE terminales ADD COLUMN ` + c.n + ` ` + c.def); err != nil {
				return err
			}
		}
	}
	return nil
}
