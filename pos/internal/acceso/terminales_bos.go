package acceso

import (
	"database/sql"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// TerminalBOS: terminal (dispositivo de pista/caja/panel) registrada en el BOS. El BOS genera la clave, la muestra
// una sola vez y envía solo su hash (sha256 en hexadecimal, el mismo que guarda el POS). Los fallos y el bloqueo por
// intentos son locales y no se tocan al actualizar.
//
// Registro (docs/REGISTRO_TERMINALES.md): el BOS da de alta la terminal con su IP y su identificador de dispositivo
// (serial o ANDROID_ID) y SIN clave; queda PENDIENTE en el POS hasta registrarla con un código de 6 dígitos. La clave
// la genera el POS al registrar y solo su hash sube al BOS. `clave_hash` sigue aceptándose (terminal ya registrada
// o clave puesta por el BOS); si la terminal no trae IP, no se limita por IP.
type TerminalBOS struct {
	ID          string `json:"id"`
	Nombre      string `json:"nombre"`
	Tipo        string `json:"tipo"`
	Activa      bool   `json:"activa"`
	ClaveHash   string `json:"clave_hash,omitempty"`
	IP          string `json:"ip,omitempty"`
	Dispositivo string `json:"dispositivo,omitempty"`
	Version     int    `json:"version"`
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
	t.Dispositivo = strings.TrimSpace(t.Dispositivo)
	if t.ID == "" || len([]rune(nombre)) < 2 || len([]rune(nombre)) > 60 || !tiposTerminal[t.Tipo] || t.Version < 1 || len(t.Dispositivo) > 100 {
		return false, "terminal inválida", nil
	}
	if t.ClaveHash != "" && !reHash.MatchString(t.ClaveHash) {
		return false, "terminal inválida", nil
	}
	if t.IP != "" {
		ip := net.ParseIP(t.IP)
		if ip == nil {
			return false, "IP inválida", nil
		}
		t.IP = ip.String()
	}
	if t.ClaveHash == "" && (t.IP == "" || t.Dispositivo == "") {
		return false, "sin clave: la terminal necesita IP y dispositivo para registrarse", nil
	}
	err = s.tx(func(tx *sql.Tx) error {
		var ver, reg int
		var hash, disp, ipVieja string
		e := tx.QueryRow(`SELECT version,clave_hash,dispositivo,registrada,ip FROM terminales WHERE id=?`, t.ID).Scan(&ver, &hash, &disp, &reg, &ipVieja)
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
		nueva, registrada := t.ClaveHash, 1
		switch {
		case t.ClaveHash != "":
			// clave puesta por el BOS: queda registrada
		case !existe, disp != t.Dispositivo, reg == 0:
			// terminal nueva, o con otro dispositivo (equipo cambiado): pendiente hasta registrarla con un código
			nueva, registrada = "pendiente:"+t.ID, 0
		default:
			nueva = hash // misma terminal registrada: el BOS no manda clave y se conserva la que generó el POS
		}
		cerrar := existe && (!t.Activa || nueva != hash)
		if existe {
			_, e = tx.Exec(`UPDATE terminales SET nombre=?,tipo=?,activa=?,clave_hash=?,ip=?,dispositivo=?,registrada=?,version=?,origen='bos' WHERE id=?`,
				nombre, t.Tipo, act, nueva, t.IP, t.Dispositivo, registrada, t.Version, t.ID)
			// un código pendiente no vale si cambió el equipo o la IP, o si se desactivó; un registro por subir no vale si el BOS fijó otra clave
			if e == nil && (!t.Activa || disp != t.Dispositivo || ipVieja != t.IP) {
				_, e = tx.Exec(`UPDATE terminales SET codigo_hash='',codigo_vence='',codigo_intentos=0 WHERE id=?`, t.ID)
			}
			if e == nil && nueva != hash {
				_, e = tx.Exec(`UPDATE terminales SET registro_subir=0 WHERE id=?`, t.ID)
			}
		} else {
			_, e = tx.Exec(`INSERT INTO terminales(id,nombre,tipo,clave_hash,activa,ip,dispositivo,registrada,version,origen,creada) VALUES(?,?,?,?,?,?,?,?,?,'bos',?)`,
				t.ID, nombre, t.Tipo, nueva, act, t.IP, t.Dispositivo, registrada, t.Version, s.ts())
		}
		if e != nil {
			if strings.Contains(e.Error(), "UNIQUE") {
				motivo = "clave o dispositivo repetido con otra terminal"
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
		return s.audit(tx, t.ID, "", "bos", "TERMINAL_BOS", fmt.Sprintf("v%d activa=%v registrada=%v", t.Version, t.Activa, registrada == 1))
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
	for _, c := range []struct{ n, def string }{{"origen", "TEXT NOT NULL DEFAULT 'local'"}, {"version", "INTEGER NOT NULL DEFAULT 0"},
		// registro por código (docs/REGISTRO_TERMINALES.md); las terminales ya existentes quedan registradas
		{"ip", "TEXT NOT NULL DEFAULT ''"}, {"dispositivo", "TEXT NOT NULL DEFAULT ''"}, {"registrada", "INTEGER NOT NULL DEFAULT 1"},
		{"codigo_hash", "TEXT NOT NULL DEFAULT ''"}, {"codigo_vence", "TEXT NOT NULL DEFAULT ''"}, {"codigo_intentos", "INTEGER NOT NULL DEFAULT 0"},
		{"registro_subir", "INTEGER NOT NULL DEFAULT 0"}, {"registrada_en", "TEXT NOT NULL DEFAULT ''"}} {
		if !tiene[c.n] {
			if _, err := db.Exec(`ALTER TABLE terminales ADD COLUMN ` + c.n + ` ` + c.def); err != nil {
				return err
			}
		}
	}
	_, err = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ux_terminal_dispositivo ON terminales(dispositivo) WHERE dispositivo<>''`)
	return err
}
