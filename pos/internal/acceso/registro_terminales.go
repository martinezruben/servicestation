package acceso

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"time"
)

// Registro de terminales por código (docs/REGISTRO_TERMINALES.md): el BOS da de alta la terminal (IP + dispositivo);
// en el POS se pulsa "Registrar esta terminal", que genera un código de 6 dígitos de un solo uso; se teclea en la
// terminal y, si todo coincide, el POS genera su clave y la entrega una sola vez.

const (
	CodigoVida        = 5 * time.Minute
	MaxIntentosCodigo = 5
)

var (
	ErrDispositivoDesconocido = errors.New("esta terminal no está dada de alta en el BOS")
	ErrIPNoCoincide           = errors.New("la terminal no está en la IP registrada en el BOS")
	ErrCodigoInvalido         = errors.New("código incorrecto o vencido")
	ErrSinDispositivo         = errors.New("la terminal no tiene IP y dispositivo registrados; se da de alta en el BOS")
)

// RegistroTerminal: registro hecho en el POS que sube al BOS (solo el hash de la clave) hasta su ack.
type RegistroTerminal struct {
	ID           string `json:"id"`
	ClaveHash    string `json:"clave_hash"`
	Dispositivo  string `json:"dispositivo"`
	IP           string `json:"ip"`
	RegistradaEn string `json:"registrada_en"`
}

type AckTerminal struct {
	ID        string `json:"id"`
	ClaveHash string `json:"clave_hash"`
}

func (s *Servicio) codigoIdx(id, codigo string) string {
	m := hmac.New(sha256.New, s.secretoLoc)
	m.Write([]byte("registro:" + id + ":" + codigo))
	return hex.EncodeToString(m.Sum(nil))
}

// GenerarCodigo crea el código de registro de una terminal dada de alta (también sirve para re-registrar una ya
// registrada, p. ej. si se reinstaló la app: la clave anterior deja de valer al completarse). Reemplaza uno previo.
func (s *Servicio) GenerarCodigo(actor *Sesion, id string) (string, time.Time, error) {
	if !actor.Tiene(TerminalesAdministrar) {
		return "", time.Time{}, ErrSinPermiso
	}
	return s.generarCodigo(id, actor.Usuario.ID)
}

// CodigoLocal: igual, desde la línea de comandos con acceso físico a la base (para registrar el primer panel).
func (s *Servicio) CodigoLocal(id string) (string, time.Time, error) {
	return s.generarCodigo(id, "cli")
}

func (s *Servicio) generarCodigo(id, actor string) (string, time.Time, error) {
	var act int
	var disp, ip string
	err := s.db.QueryRow(`SELECT activa,dispositivo,ip FROM terminales WHERE id=?`, id).Scan(&act, &disp, &ip)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && act == 0) {
		return "", time.Time{}, ErrNoExiste
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if disp == "" || ip == "" {
		return "", time.Time{}, ErrSinDispositivo
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", time.Time{}, err
	}
	codigo := fmt.Sprintf("%06d", n.Int64())
	vence := s.Ahora().Add(CodigoVida)
	err = s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE terminales SET codigo_hash=?,codigo_vence=?,codigo_intentos=0 WHERE id=?`,
			s.codigoIdx(id, codigo), vence.UTC().Format(time.RFC3339Nano), id); err != nil {
			return err
		}
		return s.audit(tx, id, "", actor, "CODIGO_REGISTRO", "generado")
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return codigo, vence, nil
}

// Registrar completa el registro: la terminal manda su dispositivo y el código; ip es la dirección desde la que
// llega la petición y debe ser la registrada en el BOS. Devuelve la clave una sola vez.
func (s *Servicio) Registrar(dispositivo, ip, codigo string) (*Terminal, string, error) {
	var id, ipReg, hash, vence string
	var intentos int
	err := s.db.QueryRow(`SELECT id,ip,codigo_hash,codigo_vence,codigo_intentos FROM terminales WHERE dispositivo=? AND dispositivo<>'' AND activa=1`, dispositivo).
		Scan(&id, &ipReg, &hash, &vence, &intentos)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrDispositivoDesconocido
	}
	if err != nil {
		return nil, "", err
	}
	if ipReg == "" || ipReg != ip {
		s.audit(s.db, id, "", "", "REGISTRO_RECHAZADO", "IP "+ip)
		return nil, "", ErrIPNoCoincide
	}
	if hash == "" || intentos >= MaxIntentosCodigo || !s.Ahora().Before(parse(vence)) || !reCodigo.MatchString(codigo) {
		if hash != "" && intentos < MaxIntentosCodigo && s.Ahora().Before(parse(vence)) {
			s.falloCodigo(id) // código mal formado también cuenta
		}
		return nil, "", ErrCodigoInvalido
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(s.codigoIdx(id, codigo))) != 1 {
		s.falloCodigo(id)
		return nil, "", ErrCodigoInvalido
	}
	clave := nuevaClave()
	var t *Terminal
	err = s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE terminales SET clave_hash=?,registrada=1,codigo_hash='',codigo_vence='',codigo_intentos=0,
			registro_subir=1,registrada_en=?,fallos=0,bloqueada_hasta='' WHERE id=?`, hashSecreto(clave), s.ts(), id); err != nil {
			return err
		}
		if err := s.cerrarSesionesDe(tx, "terminal_id", id, ""); err != nil {
			return err
		}
		return s.audit(tx, id, "", "", "TERMINAL_REGISTRADA", "IP "+ip)
	})
	if err != nil {
		return nil, "", err
	}
	t, err = s.terminalPorId(id)
	if err != nil {
		return nil, "", err
	}
	return t, clave, nil
}

var reCodigo = regexp.MustCompile(`^[0-9]{6}$`)

func (s *Servicio) falloCodigo(id string) {
	s.db.Exec(`UPDATE terminales SET codigo_intentos=codigo_intentos+1 WHERE id=?`, id)
	var n int
	if s.db.QueryRow(`SELECT codigo_intentos FROM terminales WHERE id=?`, id).Scan(&n) == nil && n >= MaxIntentosCodigo {
		s.db.Exec(`UPDATE terminales SET codigo_hash='' WHERE id=?`, id)
		s.audit(s.db, id, "", "", "CODIGO_REGISTRO", "anulado por intentos")
	}
}

// VerificarOrigen: una terminal con IP registrada solo puede usarse desde esa IP (sin IP registrada no se limita:
// terminales locales del modo autónomo). Se llama en cada petición con clave de terminal.
func (s *Servicio) VerificarOrigen(claveTerminal, ip string) error {
	if claveTerminal == "" {
		return nil // lo rechaza la autenticación
	}
	var ipReg string
	err := s.db.QueryRow(`SELECT ip FROM terminales WHERE clave_hash=?`, hashSecreto(claveTerminal)).Scan(&ipReg)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // clave desconocida: lo rechaza la autenticación
	}
	if err != nil {
		return err
	}
	if ipReg != "" && ipReg != ip {
		return ErrIPNoCoincide
	}
	return nil
}

// RegistrosPorSubir son los registros hechos en el POS que el BOS aún no confirmó.
func (s *Servicio) RegistrosPorSubir() ([]RegistroTerminal, error) {
	rows, err := s.db.Query(`SELECT id,clave_hash,dispositivo,ip,registrada_en FROM terminales WHERE registro_subir=1 AND origen='bos' ORDER BY id LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RegistroTerminal{}
	for rows.Next() {
		var r RegistroTerminal
		if err := rows.Scan(&r.ID, &r.ClaveHash, &r.Dispositivo, &r.IP, &r.RegistradaEn); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AplicarAckTerminales cierra los registros confirmados (solo si la clave guardada sigue siendo la enviada).
func (s *Servicio) AplicarAckTerminales(acks []AckTerminal) error {
	for _, a := range acks {
		if _, err := s.db.Exec(`UPDATE terminales SET registro_subir=0 WHERE id=? AND clave_hash=?`, a.ID, a.ClaveHash); err != nil {
			return err
		}
	}
	return nil
}
