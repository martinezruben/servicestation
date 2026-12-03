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
		if !existe && (u.Pin == nil || u.Pin.Idx == "" || u.Pin.Version < 1) {
			motivo = "usuario nuevo sin PIN"
			return nil
		}
		n, perfil, act := s.ts(), nombrePerfil(u.Perfil), 0
		if u.Activo {
			act = 1
		}
		cerrar := existe && !u.Activo
		// El PIN solo se toma si el BOS manda una versión mayor que la que el POS tiene (el BOS gana cualquier
		// conflicto con un cambio hecho en el POS, que queda descartado: pin_subir=0).
		if u.Pin != nil && u.Pin.Idx != "" && (!existe || u.Pin.Version > pver) {
			if existe && u.Pin.Idx != idx {
				cerrar = true
			}
			tmp := 0
			if u.Pin.Temporal {
				tmp = 1
			}
			if existe {
				_, e = tx.Exec(`UPDATE usuarios SET nombre=?,perfil=?,activo=?,pin_idx=?,pin_temporal=?,pin_version=?,pin_subir=0,pin_base=0,version=?,origen='bos',actualizado=? WHERE id=?`,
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
	for _, c := range []struct{ n, def string }{{"origen", "TEXT NOT NULL DEFAULT 'local'"}, {"version", "INTEGER NOT NULL DEFAULT 0"}, {"pin_version", "INTEGER NOT NULL DEFAULT 0"},
		{"pin_subir", "INTEGER NOT NULL DEFAULT 0"}, {"pin_base", "INTEGER NOT NULL DEFAULT 0"}} {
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

// CambioPIN: PIN cambiado en el POS que el BOS aún no confirmó. BaseVersion es la versión del PIN sobre la que se
// hizo el cambio: si el BOS ya tiene una más nueva, el BOS gana.
type CambioPIN struct {
	UsuarioID   string `json:"usuario_id"`
	PinIdx      string `json:"pin_idx"`
	BaseVersion int    `json:"base_version"`
}

// AckPIN: respuesta del BOS a un CambioPIN. Aceptado: Version es la nueva versión del PIN. Rechazado (conflicto):
// el PIN del BOS llega por el directorio y reemplaza al local.
type AckPIN struct {
	UsuarioID string `json:"usuario_id"`
	Version   int    `json:"version"`
	Aceptado  bool   `json:"aceptado"`
	PinIdx    string `json:"pin_idx"`
}

// CambiosPIN devuelve los cambios de PIN hechos en el POS sin confirmar (se reenvían hasta el ack).
func (s *Servicio) CambiosPIN() ([]CambioPIN, error) {
	rows, err := s.db.Query(`SELECT id,pin_idx,pin_base FROM usuarios WHERE pin_subir=1 AND origen='bos' ORDER BY id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CambioPIN{}
	for rows.Next() {
		var c CambioPIN
		if err := rows.Scan(&c.UsuarioID, &c.PinIdx, &c.BaseVersion); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AplicarAckPIN cierra los cambios confirmados. Solo cuenta si el PIN guardado sigue siendo el que se envió
// (si el usuario lo cambió otra vez mientras tanto, ese cambio sigue pendiente).
func (s *Servicio) AplicarAckPIN(acks []AckPIN) error {
	for _, a := range acks {
		var err error
		if a.Aceptado {
			_, err = s.db.Exec(`UPDATE usuarios SET pin_subir=0,pin_base=0,pin_version=? WHERE id=? AND pin_subir=1 AND pin_idx=? AND ?>pin_version`, a.Version, a.UsuarioID, a.PinIdx, a.Version)
		} else {
			// conflicto: se descarta la marca de envío; el directorio trae el PIN ganador del BOS
			_, err = s.db.Exec(`UPDATE usuarios SET pin_subir=0 WHERE id=? AND pin_subir=1 AND pin_idx=?`, a.UsuarioID, a.PinIdx)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// UsarSecretoCadena fija el secreto común de la cadena para verificar los PIN (el BOS calcula pin.idx con el mismo).
// Solo vive en memoria: lo entrega un archivo al arrancar, nunca se guarda en la base.
func (s *Servicio) UsarSecretoCadena(secreto []byte) error {
	if len(secreto) < 16 {
		return errors.New("el secreto de la cadena debe tener al menos 16 bytes")
	}
	s.secreto = append([]byte(nil), secreto...)
	return nil
}

// EventoAcceso: una fila de la bitácora de accesos (login, fallos, bloqueos, altas, cambios de PIN…). Nunca lleva PIN
// ni claves. El id es el de la base local: junto con la estación identifica el evento en el BOS (idempotente).
type EventoAcceso struct {
	ID         int64  `json:"id"`
	TS         string `json:"ts"`
	TerminalID string `json:"terminal_id,omitempty"`
	UsuarioID  string `json:"usuario_id,omitempty"`
	ActorID    string `json:"actor_id,omitempty"`
	Accion     string `json:"accion"`
	Detalle    string `json:"detalle,omitempty"`
}

// Auditoria devuelve hasta `limite` eventos con id mayor a `desde`, en orden.
func (s *Servicio) Auditoria(desde int64, limite int) ([]EventoAcceso, error) {
	rows, err := s.db.Query(`SELECT id,ts,terminal_id,usuario_id,actor_id,accion,detalle FROM accesos WHERE id>? ORDER BY id LIMIT ?`, desde, limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EventoAcceso{}
	for rows.Next() {
		var e EventoAcceso
		if err := rows.Scan(&e.ID, &e.TS, &e.TerminalID, &e.UsuarioID, &e.ActorID, &e.Accion, &e.Detalle); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
