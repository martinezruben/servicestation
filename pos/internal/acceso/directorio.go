package acceso

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ErrGestionadoBOS: con el BOS conectado (modo BOS) los usuarios, perfiles y PIN se administran allá.
var ErrGestionadoBOS = errors.New("gestionado por el BOS")

// PerfilBOS: un perfil (rol) definido en el BOS con su lista de permisos. Los códigos que el POS no conoce se
// guardan pero no conceden nada.
type PerfilBOS struct {
	Nombre   string    `json:"nombre"`
	Permisos []Permiso `json:"permisos"`
	Version  int       `json:"version"`
}

// PinBOS: verificador del PIN que manda el BOS (nunca el PIN). Si Temporal, el usuario debe cambiarlo al entrar.
type PinBOS struct {
	Idx      string `json:"idx"`
	Version  int    `json:"version"`
	Temporal bool   `json:"temporal"`
}

// UsuarioBOS: usuario definido en el BOS. Solo trae el NOMBRE de su perfil: los permisos son del perfil.
type UsuarioBOS struct {
	ID      string  `json:"id"`
	Nombre  string  `json:"nombre"`
	Perfil  string  `json:"perfil"`
	Activo  bool    `json:"activo"`
	Version int     `json:"version"`
	Pin     *PinBOS `json:"pin,omitempty"`
}

// RechazoBOS: un usuario o perfil que el POS no pudo aplicar (nombre repetido, PIN repetido, sin PIN…).
type RechazoBOS struct {
	ID     string `json:"id"`
	Motivo string `json:"motivo"`
}

// ResultadoDirectorio resume una aplicación del directorio del BOS.
type ResultadoDirectorio struct {
	Perfiles, Usuarios int // aplicados (los repetidos o más viejos no cuentan)
	Rechazados         []RechazoBOS
}

func nombrePerfil(n string) string { return strings.ToUpper(strings.TrimSpace(n)) }

// AplicarDirectorio aplica perfiles y usuarios que bajan del BOS. Es idempotente (por nombre/id + version) y los
// perfiles se aplican antes que los usuarios. En el primer directorio recibido se desactivan los usuarios locales
// previos (no debe quedar una puerta trasera fuera del BOS) y se cierran sus sesiones. Un usuario dado de baja o
// con PIN nuevo pierde sus sesiones abiertas de inmediato.
func (s *Servicio) AplicarDirectorio(perfiles []PerfilBOS, usuarios []UsuarioBOS) (ResultadoDirectorio, error) {
	var res ResultadoDirectorio
	if err := s.tx(func(tx *sql.Tx) error {
		var v string
		err := tx.QueryRow(`SELECT valor FROM config_acceso WHERE clave='directorio_bos'`).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err := tx.Exec(`UPDATE sesiones SET cerrada=? WHERE cerrada='' AND usuario_id IN (SELECT id FROM usuarios WHERE origen='local')`, s.ts()); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE usuarios SET activo=0,actualizado=? WHERE origen='local' AND activo=1`, s.ts()); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO config_acceso(clave,valor) VALUES('directorio_bos',?)`, s.ts()); err != nil {
				return err
			}
			return s.audit(tx, "", "", "bos", "DIRECTORIO_BOS_ACTIVADO", "usuarios locales desactivados")
		}
		return err
	}); err != nil {
		return res, err
	}
	for _, p := range perfiles {
		n := nombrePerfil(p.Nombre)
		if n == "" || len(n) > 40 || p.Version < 1 {
			res.Rechazados = append(res.Rechazados, RechazoBOS{p.Nombre, "perfil inválido"})
			continue
		}
		ok, err := s.GuardarPerfil(n, p.Permisos, p.Version, "bos")
		if err != nil {
			return res, err
		}
		if ok {
			res.Perfiles++
		}
	}
	for _, u := range usuarios {
		ok, motivo, err := s.aplicarUsuario(u)
		if err != nil {
			return res, err
		}
		if motivo != "" {
			res.Rechazados = append(res.Rechazados, RechazoBOS{u.ID, motivo})
		}
		if ok {
			res.Usuarios++
		}
	}
	return res, nil
}

// aplicarUsuario: motivo != "" = rechazado por datos (no es un fallo del POS).
func (s *Servicio) aplicarUsuario(u UsuarioBOS) (aplicado bool, motivo string, err error) {
	nombre := strings.TrimSpace(u.Nombre)
	if u.ID == "" || len([]rune(nombre)) < 2 || len([]rune(nombre)) > 60 || nombrePerfil(u.Perfil) == "" || u.Version < 1 {
		return false, "usuario inválido", nil
	}
	err = s.tx(func(tx *sql.Tx) error {
		var ver int
		var idx string
		var pver int
		e := tx.QueryRow(`SELECT version,pin_idx,pin_version FROM usuarios WHERE id=?`, u.ID).Scan(&ver, &idx, &pver)
		existe := e == nil
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if existe && u.Version <= ver {
			return nil // ya lo tengo (o uno más nuevo)
		}
		if !existe && (u.Pin == nil || u.Pin.Idx == "") {
			motivo = "usuario nuevo sin PIN"
			return nil
		}
		n, perfil, act := s.ts(), nombrePerfil(u.Perfil), 0
		if u.Activo {
			act = 1
		}
		cerrar := existe && !u.Activo
		if u.Pin != nil && u.Pin.Idx != "" {
			if existe && u.Pin.Idx != idx {
				cerrar = true
			}
			tmp := 0
			if u.Pin.Temporal {
				tmp = 1
			}
			if existe {
				_, e = tx.Exec(`UPDATE usuarios SET nombre=?,perfil=?,activo=?,pin_idx=?,pin_temporal=?,pin_version=?,version=?,origen='bos',actualizado=? WHERE id=?`,
					nombre, perfil, act, u.Pin.Idx, tmp, u.Pin.Version, u.Version, n, u.ID)
			} else {
				_, e = tx.Exec(`INSERT INTO usuarios(id,nombre,perfil,pin_idx,pin_temporal,pin_version,activo,version,origen,creado,actualizado) VALUES(?,?,?,?,?,?,?,?,'bos',?,?)`,
					u.ID, nombre, perfil, u.Pin.Idx, tmp, u.Pin.Version, act, u.Version, n, n)
			}
		} else {
			_, e = tx.Exec(`UPDATE usuarios SET nombre=?,perfil=?,activo=?,version=?,origen='bos',actualizado=? WHERE id=?`,
				nombre, perfil, act, u.Version, n, u.ID)
		}
		if e != nil {
			if strings.Contains(e.Error(), "UNIQUE") {
				motivo = "nombre o PIN repetido entre usuarios activos"
				return errRevertir
			}
			return e
		}
		if cerrar {
			if e := s.cerrarSesionesDe(tx, "usuario_id", u.ID, ""); e != nil {
				return e
			}
		}
		aplicado = true
		return s.audit(tx, "", u.ID, "bos", "USUARIO_BOS", fmt.Sprintf("v%d perfil=%s activo=%v", u.Version, perfil, u.Activo))
	})
	if errors.Is(err, errRevertir) {
		return false, motivo, nil
	}
	return aplicado, motivo, err
}

var errRevertir = errors.New("revertir")

// migrarUsuarios agrega a `usuarios` lo del directorio del BOS: origen (local|bos), version y version del PIN.
func migrarUsuarios(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(usuarios)`)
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
	for _, c := range []struct{ n, def string }{{"origen", "TEXT NOT NULL DEFAULT 'local'"}, {"version", "INTEGER NOT NULL DEFAULT 0"}, {"pin_version", "INTEGER NOT NULL DEFAULT 0"}} {
		if !tiene[c.n] {
			if _, err := db.Exec(`ALTER TABLE usuarios ADD COLUMN ` + c.n + ` ` + c.def); err != nil {
				return err
			}
		}
	}
	return nil
}

// IndicePIN: verificador del PIN con el secreto de este POS (hasta que la cadena comparta un secreto, etapa 4).
func (s *Servicio) IndicePIN(pin string) string { return s.pinIdx(pin) }

// ActivarModoBOS: usuarios, perfiles y PIN los administra el BOS; la administración local responde ErrGestionadoBOS.
func (s *Servicio) ActivarModoBOS() { s.ModoBOS = true }
