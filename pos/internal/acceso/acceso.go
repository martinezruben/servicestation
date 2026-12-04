package acceso

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	ErrNoAutenticado    = errors.New("sesión inválida o vencida")
	ErrSinPermiso       = errors.New("sin permiso para esta operación")
	ErrCredenciales     = errors.New("PIN incorrecto")
	ErrTerminalInvalida = errors.New("terminal no registrada o desactivada")
	ErrPINFormato       = errors.New("el PIN debe tener exactamente 4 dígitos")
	ErrPINDebil         = errors.New("PIN demasiado simple (dígitos repetidos o en secuencia)")
	ErrPINEnUso         = errors.New("ese PIN ya lo usa otro usuario")
	ErrPINIgual         = errors.New("el PIN nuevo debe ser distinto al actual")
	ErrNombre           = errors.New("el nombre debe tener de 2 a 60 caracteres")
	ErrNombreEnUso      = errors.New("ya existe un usuario activo con ese nombre")
	ErrPerfil           = errors.New("perfil inválido")
	ErrTipoTerminal     = errors.New("tipo de terminal inválido (pista, caja o panel)")
	ErrNoExiste         = errors.New("no existe")
	ErrAutoModificacion = errors.New("no puede cambiarse su propio perfil ni desactivarse")
	ErrYaInicializado   = errors.New("ya existen usuarios")
)

// ErrBloqueada: la terminal está bloqueada por intentos fallidos.
type ErrBloqueada struct{ Hasta time.Time }

func (e ErrBloqueada) Error() string { return "terminal bloqueada por intentos fallidos" }

type Usuario struct {
	ID          string `json:"id"`
	Nombre      string `json:"nombre"`
	Perfil      Perfil `json:"perfil"`
	Activo      bool   `json:"activo"`
	PinTemporal bool   `json:"pin_temporal"`
}

type Terminal struct {
	ID             string    `json:"id"`
	Nombre         string    `json:"nombre"`
	Tipo           string    `json:"tipo"`
	Activa         bool      `json:"activa"`
	Fallos         int       `json:"fallos"`
	BloqueadaHasta time.Time `json:"bloqueada_hasta,omitempty"`
	// registro por código (docs/REGISTRO_TERMINALES.md)
	IP           string `json:"ip,omitempty"`
	Dispositivo  string `json:"dispositivo,omitempty"`
	Registrada   bool   `json:"registrada"`
	CodigoActivo bool   `json:"codigo_activo,omitempty"`
}

type Sesion struct {
	Usuario    Usuario
	TerminalID string
	hash       string
	permisos   map[Permiso]bool
}

// Tiene: los permisos son los de su PERFIL (tabla perfiles) al momento de la petición.
func (s *Sesion) Tiene(p Permiso) bool { return s.permisos[p] }

// ListaPermisos devuelve los permisos de su perfil, ordenados.
func (s *Sesion) ListaPermisos() []Permiso {
	out := make([]Permiso, 0, len(s.permisos))
	for p := range s.permisos {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

type Servicio struct {
	db          *sql.DB
	ModoBOS     bool   // usuarios/perfiles/PIN los administra el BOS (docs/USUARIOS_BOS.md)
	secreto     []byte // verificador del PIN: el local o, en modo BOS, el de la cadena
	secretoLoc  []byte // secreto de este POS (códigos de registro): lo comparten el POS en marcha y la línea de comandos
	Ahora       func() time.Time
	Inactividad time.Duration // sesión sin uso
	Maxima      time.Duration // duración absoluta
	MaxFallos   int           // fallos seguidos antes de bloquear la terminal
}

const esquema = `
CREATE TABLE IF NOT EXISTS config_acceso(clave TEXT PRIMARY KEY, valor TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS usuarios(
  id TEXT PRIMARY KEY,
  nombre TEXT NOT NULL,
  perfil TEXT NOT NULL,
  pin_idx TEXT NOT NULL,
  pin_temporal INTEGER NOT NULL DEFAULT 0,
  activo INTEGER NOT NULL DEFAULT 1,
  creado TEXT NOT NULL,
  actualizado TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS ux_usuario_pin ON usuarios(pin_idx) WHERE activo=1;
CREATE UNIQUE INDEX IF NOT EXISTS ux_usuario_nombre ON usuarios(lower(nombre)) WHERE activo=1;
-- RBAC: el permiso lo tiene el PERFIL (rol); el usuario solo tiene un perfil. En modo autónomo hay tres perfiles de
-- fábrica; con el BOS, el BOS define los perfiles y sus permisos y bajan al POS (docs/USUARIOS_BOS.md).
CREATE TABLE IF NOT EXISTS perfiles(
  nombre TEXT PRIMARY KEY,
  permisos TEXT NOT NULL,
  version INTEGER NOT NULL DEFAULT 0,
  origen TEXT NOT NULL DEFAULT 'fabrica',
  actualizado TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS terminales(
  id TEXT PRIMARY KEY,
  nombre TEXT NOT NULL,
  tipo TEXT NOT NULL,
  clave_hash TEXT NOT NULL UNIQUE,
  activa INTEGER NOT NULL DEFAULT 1,
  fallos INTEGER NOT NULL DEFAULT 0,
  bloqueada_hasta TEXT NOT NULL DEFAULT '',
  creada TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sesiones(
  token_hash TEXT PRIMARY KEY,
  usuario_id TEXT NOT NULL REFERENCES usuarios(id),
  terminal_id TEXT NOT NULL REFERENCES terminales(id),
  creada TEXT NOT NULL,
  ultima TEXT NOT NULL,
  cerrada TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS ix_sesiones_usuario ON sesiones(usuario_id) WHERE cerrada='';
CREATE INDEX IF NOT EXISTS ix_sesiones_terminal ON sesiones(terminal_id) WHERE cerrada='';
CREATE TABLE IF NOT EXISTS accesos(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts TEXT NOT NULL,
  terminal_id TEXT NOT NULL DEFAULT '',
  usuario_id TEXT NOT NULL DEFAULT '',
  actor_id TEXT NOT NULL DEFAULT '',
  accion TEXT NOT NULL,
  detalle TEXT NOT NULL DEFAULT ''
);
`

func Nuevo(db *sql.DB) (*Servicio, error) {
	if _, err := db.Exec(esquema); err != nil {
		return nil, err
	}
	// perfiles de fábrica: solo se crean los que faltan; nunca pisan un perfil ya guardado (p. ej. uno que bajó del BOS)
	for perfil := range permisos {
		if _, err := db.Exec(`INSERT OR IGNORE INTO perfiles(nombre,permisos,origen,actualizado) VALUES(?,?,'fabrica',?)`,
			string(perfil), jsonPermisos(Permisos(perfil)), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return nil, err
		}
	}
	if err := migrarUsuarios(db); err != nil {
		return nil, err
	}
	if err := migrarTerminales(db); err != nil {
		return nil, err
	}
	var v string
	err := db.QueryRow(`SELECT valor FROM config_acceso WHERE clave='secreto_pin'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		b := make([]byte, 32)
		rand.Read(b)
		if _, err := db.Exec(`INSERT OR IGNORE INTO config_acceso(clave,valor) VALUES('secreto_pin',?)`, hex.EncodeToString(b)); err != nil {
			return nil, err
		}
		err = db.QueryRow(`SELECT valor FROM config_acceso WHERE clave='secreto_pin'`).Scan(&v)
	}
	if err != nil {
		return nil, err
	}
	sec, err := hex.DecodeString(v)
	if err != nil {
		return nil, err
	}
	return &Servicio{db: db, secreto: sec, secretoLoc: sec, Ahora: time.Now, Inactividad: 30 * time.Minute, Maxima: 12 * time.Hour, MaxFallos: 5}, nil
}

// ---------- utilidades ----------

type ejecutor interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
}

func (s *Servicio) ts() string { return s.Ahora().UTC().Format(time.RFC3339Nano) }

func parse(x string) time.Time { t, _ := time.Parse(time.RFC3339Nano, x); return t }

func hashSecreto(x string) string { h := sha256.Sum256([]byte(x)); return hex.EncodeToString(h[:]) }

func nuevoID(pref string) string {
	b := make([]byte, 8)
	rand.Read(b)
	return pref + "_" + hex.EncodeToString(b)
}

func (s *Servicio) pinIdx(pin string) string {
	m := hmac.New(sha256.New, s.secreto)
	m.Write([]byte(pin))
	return hex.EncodeToString(m.Sum(nil))
}

var reDigitos = regexp.MustCompile(`^[0-9]{4}$`)

func validarPIN(p string) error {
	if !reDigitos.MatchString(p) {
		return ErrPINFormato
	}
	igual, asc, desc := true, true, true
	for i := 1; i < len(p); i++ {
		if p[i] != p[0] {
			igual = false
		}
		if p[i] != p[i-1]+1 {
			asc = false
		}
		if p[i] != p[i-1]-1 {
			desc = false
		}
	}
	if igual || asc || desc {
		return ErrPINDebil
	}
	return nil
}

func traducir(err error) error {
	if err == nil {
		return nil
	}
	m := err.Error()
	switch {
	case strings.Contains(m, "pin_idx") || strings.Contains(m, "ux_usuario_pin"):
		return ErrPINEnUso
	case strings.Contains(m, "UNIQUE"):
		return ErrNombreEnUso
	}
	return err
}

func (s *Servicio) audit(e ejecutor, terminal, usuario, actor, accion, detalle string) error {
	_, err := e.Exec(`INSERT INTO accesos(ts,terminal_id,usuario_id,actor_id,accion,detalle) VALUES(?,?,?,?,?,?)`,
		s.ts(), terminal, usuario, actor, accion, detalle)
	return err
}

func (s *Servicio) tx(f func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Servicio) cerrarSesionesDe(e ejecutor, col, id, salvo string) error {
	_, err := e.Exec(`UPDATE sesiones SET cerrada=? WHERE `+col+`=? AND cerrada='' AND token_hash<>?`, s.ts(), id, salvo)
	return err
}

// ---------- login y sesiones ----------

func (s *Servicio) terminalPorClave(clave string) (*Terminal, error) {
	if clave == "" {
		return nil, ErrTerminalInvalida
	}
	var t Terminal
	var act int
	var bl string
	err := s.db.QueryRow(`SELECT id,nombre,tipo,activa,fallos,bloqueada_hasta FROM terminales WHERE clave_hash=? AND registrada=1`, hashSecreto(clave)).
		Scan(&t.ID, &t.Nombre, &t.Tipo, &act, &t.Fallos, &bl)
	if err != nil || act == 0 {
		return nil, ErrTerminalInvalida
	}
	t.Activa = true
	t.BloqueadaHasta = parse(bl)
	return &t, nil
}

func (s *Servicio) registrarFallo(t *Terminal, motivo string) error {
	if _, err := s.db.Exec(`UPDATE terminales SET fallos=fallos+1 WHERE id=?`, t.ID); err != nil {
		return err
	}
	var f int
	if err := s.db.QueryRow(`SELECT fallos FROM terminales WHERE id=?`, t.ID).Scan(&f); err != nil {
		return err
	}
	s.audit(s.db, t.ID, "", "", "PIN_FALLIDO", fmt.Sprintf("%s (fallo %d)", motivo, f))
	if f >= s.MaxFallos {
		espera := time.Minute << min(f-s.MaxFallos, 4) // 1,2,4,8,16 min
		if espera > 15*time.Minute {
			espera = 15 * time.Minute
		}
		hasta := s.Ahora().Add(espera).UTC().Format(time.RFC3339Nano)
		if _, err := s.db.Exec(`UPDATE terminales SET bloqueada_hasta=? WHERE id=?`, hasta, t.ID); err != nil {
			return err
		}
		s.audit(s.db, t.ID, "", "", "TERMINAL_BLOQUEADA", espera.String())
	}
	return nil
}

// Login valida el PIN en una terminal registrada y abre sesión. Devuelve el token (se muestra una sola vez).
func (s *Servicio) Login(claveTerminal, pin string) (string, *Sesion, error) {
	t, err := s.terminalPorClave(claveTerminal)
	if err != nil {
		return "", nil, err
	}
	if t.BloqueadaHasta.After(s.Ahora()) {
		s.audit(s.db, t.ID, "", "", "LOGIN_RECHAZADO", "terminal bloqueada")
		return "", nil, ErrBloqueada{t.BloqueadaHasta}
	}
	var u Usuario
	var pt int
	var perm string
	err = sql.ErrNoRows
	if reDigitos.MatchString(pin) {
		err = s.db.QueryRow(`SELECT u.id,u.nombre,u.perfil,u.pin_temporal,COALESCE(p.permisos,'') FROM usuarios u LEFT JOIN perfiles p ON p.nombre=u.perfil
			WHERE u.pin_idx=? AND u.activo=1`, s.pinIdx(pin)).
			Scan(&u.ID, &u.Nombre, &u.Perfil, &pt, &perm)
	}
	if errors.Is(err, sql.ErrNoRows) {
		if e := s.registrarFallo(t, "PIN desconocido"); e != nil {
			return "", nil, e
		}
		return "", nil, ErrCredenciales
	}
	if err != nil {
		return "", nil, err
	}
	u.Activo, u.PinTemporal = true, pt == 1
	b := make([]byte, 32)
	rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	h := hashSecreto(token)
	err = s.tx(func(tx *sql.Tx) error {
		if err := s.cerrarSesionesDe(tx, "terminal_id", t.ID, ""); err != nil {
			return err
		}
		n := s.ts()
		if _, err := tx.Exec(`INSERT INTO sesiones(token_hash,usuario_id,terminal_id,creada,ultima) VALUES(?,?,?,?,?)`, h, u.ID, t.ID, n, n); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE terminales SET fallos=0, bloqueada_hasta='' WHERE id=?`, t.ID); err != nil {
			return err
		}
		return s.audit(tx, t.ID, u.ID, u.ID, "LOGIN", "")
	})
	if err != nil {
		return "", nil, err
	}
	return token, &Sesion{Usuario: u, TerminalID: t.ID, hash: h, permisos: setPermisos(perm)}, nil
}

// Autenticar valida token + clave de la terminal en cada petición.
func (s *Servicio) Autenticar(claveTerminal, token string) (*Sesion, error) {
	if token == "" || claveTerminal == "" {
		return nil, ErrNoAutenticado
	}
	h := hashSecreto(token)
	var creada, ultima, tclave, perm string
	var u Usuario
	var tid string
	var pt, ua, ta int
	err := s.db.QueryRow(`SELECT s.creada,s.ultima,u.id,u.nombre,u.perfil,u.pin_temporal,u.activo,COALESCE(p.permisos,''),t.id,t.activa,t.clave_hash
		FROM sesiones s JOIN usuarios u ON u.id=s.usuario_id JOIN terminales t ON t.id=s.terminal_id
		LEFT JOIN perfiles p ON p.nombre=u.perfil
		WHERE s.token_hash=? AND s.cerrada=''`, h).Scan(&creada, &ultima, &u.ID, &u.Nombre, &u.Perfil, &pt, &ua, &perm, &tid, &ta, &tclave)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoAutenticado
	}
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(tclave), []byte(hashSecreto(claveTerminal))) != 1 || ua == 0 || ta == 0 {
		return nil, ErrNoAutenticado
	}
	now := s.Ahora()
	if now.Sub(parse(ultima)) > s.Inactividad || now.Sub(parse(creada)) > s.Maxima {
		s.db.Exec(`UPDATE sesiones SET cerrada=? WHERE token_hash=?`, s.ts(), h)
		return nil, ErrNoAutenticado
	}
	if now.Sub(parse(ultima)) > 30*time.Second {
		s.db.Exec(`UPDATE sesiones SET ultima=? WHERE token_hash=?`, s.ts(), h)
	}
	u.Activo, u.PinTemporal = true, pt == 1
	return &Sesion{Usuario: u, TerminalID: tid, hash: h, permisos: setPermisos(perm)}, nil
}

func (s *Servicio) Logout(ses *Sesion) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE sesiones SET cerrada=? WHERE token_hash=? AND cerrada=''`, s.ts(), ses.hash); err != nil {
			return err
		}
		return s.audit(tx, ses.TerminalID, ses.Usuario.ID, ses.Usuario.ID, "LOGOUT", "")
	})
}

// CambiarPIN lo hace el propio usuario; quita la marca de PIN temporal y cierra sus otras sesiones.
func (s *Servicio) CambiarPIN(ses *Sesion, actual, nuevo string) error {
	if err := validarPIN(nuevo); err != nil {
		return err
	}
	if actual == nuevo {
		return ErrPINIgual
	}
	var idx string
	if err := s.db.QueryRow(`SELECT pin_idx FROM usuarios WHERE id=?`, ses.Usuario.ID).Scan(&idx); err != nil {
		return err
	}
	if !reDigitos.MatchString(actual) || subtle.ConstantTimeCompare([]byte(idx), []byte(s.pinIdx(actual))) != 1 {
		if t, err := s.terminalPorId(ses.TerminalID); err == nil {
			s.registrarFallo(t, "cambio de PIN con PIN actual errado")
		}
		return ErrCredenciales
	}
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE usuarios SET pin_idx=?, pin_temporal=0, actualizado=? WHERE id=?`, s.pinIdx(nuevo), s.ts(), ses.Usuario.ID); err != nil {
			return traducir(err)
		}
		if s.ModoBOS {
			// el cambio sube al BOS con la versión base; si ya había uno sin confirmar se conserva la base original
			if _, err := tx.Exec(`UPDATE usuarios SET pin_base=CASE WHEN pin_subir=1 THEN pin_base ELSE pin_version END, pin_subir=1 WHERE id=? AND origen='bos'`, ses.Usuario.ID); err != nil {
				return err
			}
		}
		if err := s.cerrarSesionesDe(tx, "usuario_id", ses.Usuario.ID, ses.hash); err != nil {
			return err
		}
		return s.audit(tx, ses.TerminalID, ses.Usuario.ID, ses.Usuario.ID, "PIN_CAMBIADO", "")
	})
}

// ---------- usuarios ----------

func (s *Servicio) CrearUsuario(actor *Sesion, nombre string, perfil Perfil, pin string) (*Usuario, error) {
	if s.ModoBOS {
		return nil, ErrGestionadoBOS
	}
	if !actor.Tiene(UsuariosAdministrar) {
		return nil, ErrSinPermiso
	}
	nombre = strings.TrimSpace(nombre)
	if n := len([]rune(nombre)); n < 2 || n > 60 {
		return nil, ErrNombre
	}
	if !perfil.Valido() {
		return nil, ErrPerfil
	}
	if err := validarPIN(pin); err != nil {
		return nil, err
	}
	u := &Usuario{ID: nuevoID("u"), Nombre: nombre, Perfil: perfil, Activo: true, PinTemporal: true}
	err := s.tx(func(tx *sql.Tx) error {
		n := s.ts()
		if _, err := tx.Exec(`INSERT INTO usuarios(id,nombre,perfil,pin_idx,pin_temporal,activo,creado,actualizado) VALUES(?,?,?,?,1,1,?,?)`,
			u.ID, u.Nombre, string(u.Perfil), s.pinIdx(pin), n, n); err != nil {
			return traducir(err)
		}
		return s.audit(tx, actor.TerminalID, u.ID, actor.Usuario.ID, "USUARIO_CREADO", string(perfil))
	})
	if err != nil {
		return nil, err
	}
	return u, nil
}

type Cambios struct {
	Nombre *string
	Perfil *Perfil
	Activo *bool
}

func leerUsuario(e ejecutor, id string) (*Usuario, error) {
	var u Usuario
	var a, pt int
	err := e.QueryRow(`SELECT id,nombre,perfil,activo,pin_temporal FROM usuarios WHERE id=?`, id).Scan(&u.ID, &u.Nombre, &u.Perfil, &a, &pt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoExiste
	}
	if err != nil {
		return nil, err
	}
	u.Activo, u.PinTemporal = a == 1, pt == 1
	return &u, nil
}

func (s *Servicio) ActualizarUsuario(actor *Sesion, id string, c Cambios) (*Usuario, error) {
	if s.ModoBOS {
		return nil, ErrGestionadoBOS
	}
	if !actor.Tiene(UsuariosAdministrar) {
		return nil, ErrSinPermiso
	}
	var res *Usuario
	err := s.tx(func(tx *sql.Tx) error {
		u, err := leerUsuario(tx, id)
		if err != nil {
			return err
		}
		det := []string{}
		if c.Nombre != nil {
			n := strings.TrimSpace(*c.Nombre)
			if l := len([]rune(n)); l < 2 || l > 60 {
				return ErrNombre
			}
			det = append(det, "nombre")
			u.Nombre = n
		}
		if c.Perfil != nil {
			if !c.Perfil.Valido() {
				return ErrPerfil
			}
			if id == actor.Usuario.ID && *c.Perfil != u.Perfil {
				return ErrAutoModificacion
			}
			det = append(det, fmt.Sprintf("perfil %s→%s", u.Perfil, *c.Perfil))
			u.Perfil = *c.Perfil
		}
		if c.Activo != nil {
			if id == actor.Usuario.ID && !*c.Activo {
				return ErrAutoModificacion
			}
			det = append(det, fmt.Sprintf("activo=%v", *c.Activo))
			u.Activo = *c.Activo
		}
		act := 0
		if u.Activo {
			act = 1
		}
		if _, err := tx.Exec(`UPDATE usuarios SET nombre=?,perfil=?,activo=?,actualizado=? WHERE id=?`, u.Nombre, string(u.Perfil), act, s.ts(), id); err != nil {
			return traducir(err)
		}
		// al cambiar perfil o desactivar, las sesiones abiertas dejan de valer
		if c.Perfil != nil || !u.Activo {
			if err := s.cerrarSesionesDe(tx, "usuario_id", id, ""); err != nil {
				return err
			}
		}
		res = u
		return s.audit(tx, actor.TerminalID, id, actor.Usuario.ID, "USUARIO_ACTUALIZADO", strings.Join(det, ", "))
	})
	return res, err
}

// ResetPIN asigna un PIN temporal: el usuario debe cambiarlo al entrar. El asistente solo puede con operarios.
func (s *Servicio) ResetPIN(actor *Sesion, id, pin string) error {
	if s.ModoBOS {
		return ErrGestionadoBOS
	}
	if !actor.Tiene(UsuariosResetPIN) {
		return ErrSinPermiso
	}
	if id == actor.Usuario.ID {
		return ErrSinPermiso // el propio PIN se cambia con CambiarPIN
	}
	if err := validarPIN(pin); err != nil {
		return err
	}
	return s.tx(func(tx *sql.Tx) error {
		u, err := leerUsuario(tx, id)
		if err != nil {
			return err
		}
		if actor.Usuario.Perfil != Gerente && rango[u.Perfil] >= rango[actor.Usuario.Perfil] {
			return ErrSinPermiso
		}
		if _, err := tx.Exec(`UPDATE usuarios SET pin_idx=?, pin_temporal=1, actualizado=? WHERE id=?`, s.pinIdx(pin), s.ts(), id); err != nil {
			return traducir(err)
		}
		if err := s.cerrarSesionesDe(tx, "usuario_id", id, ""); err != nil {
			return err
		}
		return s.audit(tx, actor.TerminalID, id, actor.Usuario.ID, "PIN_RESET", "")
	})
}

// Usuarios: el gerente ve todos; el resto ve a su propio nivel hacia abajo solo en lo que le toca (operarios y él mismo).
func (s *Servicio) Usuarios(actor *Sesion) ([]Usuario, error) {
	if !actor.Tiene(UsuariosVer) {
		return nil, ErrSinPermiso
	}
	rows, err := s.db.Query(`SELECT id,nombre,perfil,activo,pin_temporal FROM usuarios ORDER BY activo DESC, lower(nombre)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Usuario{}
	for rows.Next() {
		var u Usuario
		var a, pt int
		if err := rows.Scan(&u.ID, &u.Nombre, &u.Perfil, &a, &pt); err != nil {
			return nil, err
		}
		u.Activo, u.PinTemporal = a == 1, pt == 1
		if actor.Usuario.Perfil == Gerente || u.ID == actor.Usuario.ID || rango[u.Perfil] < rango[actor.Usuario.Perfil] {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

// ---------- terminales ----------

var tiposTerminal = map[string]bool{"pista": true, "caja": true, "panel": true}

func nuevaClave() string {
	b := make([]byte, 32)
	rand.Read(b)
	return "tk_" + base64.RawURLEncoding.EncodeToString(b)
}

func (s *Servicio) crearTerminal(e ejecutor, nombre, tipo, actor string) (*Terminal, string, error) {
	nombre = strings.TrimSpace(nombre)
	if n := len([]rune(nombre)); n < 2 || n > 60 {
		return nil, "", ErrNombre
	}
	if !tiposTerminal[tipo] {
		return nil, "", ErrTipoTerminal
	}
	t := &Terminal{ID: nuevoID("t"), Nombre: nombre, Tipo: tipo, Activa: true}
	clave := nuevaClave()
	if _, err := e.Exec(`INSERT INTO terminales(id,nombre,tipo,clave_hash,creada) VALUES(?,?,?,?,?)`, t.ID, nombre, tipo, hashSecreto(clave), s.ts()); err != nil {
		return nil, "", err
	}
	if err := s.audit(e, t.ID, "", actor, "TERMINAL_CREADA", tipo); err != nil {
		return nil, "", err
	}
	return t, clave, nil
}

// CrearTerminal devuelve la clave una sola vez; solo se guarda su hash.
func (s *Servicio) CrearTerminal(actor *Sesion, nombre, tipo string) (*Terminal, string, error) {
	if s.ModoBOS {
		return nil, "", ErrGestionadoBOS
	}
	if !actor.Tiene(TerminalesAdministrar) {
		return nil, "", ErrSinPermiso
	}
	var t *Terminal
	var clave string
	err := s.tx(func(tx *sql.Tx) (err error) {
		t, clave, err = s.crearTerminal(tx, nombre, tipo, actor.Usuario.ID)
		return
	})
	return t, clave, err
}

func (s *Servicio) terminalPorId(id string) (*Terminal, error) {
	var t Terminal
	var a, r int
	var bl, ch, cv string
	err := s.db.QueryRow(`SELECT id,nombre,tipo,activa,fallos,bloqueada_hasta,ip,dispositivo,registrada,codigo_hash,codigo_vence FROM terminales WHERE id=?`, id).
		Scan(&t.ID, &t.Nombre, &t.Tipo, &a, &t.Fallos, &bl, &t.IP, &t.Dispositivo, &r, &ch, &cv)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoExiste
	}
	if err != nil {
		return nil, err
	}
	t.Activa, t.BloqueadaHasta, t.Registrada = a == 1, parse(bl), r == 1
	t.CodigoActivo = ch != "" && s.Ahora().Before(parse(cv))
	return &t, nil
}

func (s *Servicio) Terminales(actor *Sesion) ([]Terminal, error) {
	if !actor.Tiene(TerminalesVer) {
		return nil, ErrSinPermiso
	}
	rows, err := s.db.Query(`SELECT id,nombre,tipo,activa,fallos,bloqueada_hasta,ip,dispositivo,registrada,codigo_hash,codigo_vence FROM terminales ORDER BY nombre`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Terminal{}
	for rows.Next() {
		var t Terminal
		var a, r int
		var bl, ch, cv string
		if err := rows.Scan(&t.ID, &t.Nombre, &t.Tipo, &a, &t.Fallos, &bl, &t.IP, &t.Dispositivo, &r, &ch, &cv); err != nil {
			return nil, err
		}
		t.Activa, t.BloqueadaHasta, t.Registrada = a == 1, parse(bl), r == 1
		t.CodigoActivo = ch != "" && s.Ahora().Before(parse(cv))
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Servicio) ActivarTerminal(actor *Sesion, id string, activa bool) error {
	if s.ModoBOS {
		return ErrGestionadoBOS
	}
	if !actor.Tiene(TerminalesAdministrar) {
		return ErrSinPermiso
	}
	return s.tx(func(tx *sql.Tx) error {
		v := 0
		if activa {
			v = 1
		}
		r, err := tx.Exec(`UPDATE terminales SET activa=? WHERE id=?`, v, id)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return ErrNoExiste
		}
		if !activa {
			if err := s.cerrarSesionesDe(tx, "terminal_id", id, ""); err != nil {
				return err
			}
		}
		return s.audit(tx, id, "", actor.Usuario.ID, "TERMINAL_ACTIVA", fmt.Sprint(activa))
	})
}

func (s *Servicio) DesbloquearTerminal(actor *Sesion, id string) error {
	if !actor.Tiene(TerminalesDesbloquear) {
		return ErrSinPermiso
	}
	return s.tx(func(tx *sql.Tx) error {
		r, err := tx.Exec(`UPDATE terminales SET fallos=0, bloqueada_hasta='' WHERE id=?`, id)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return ErrNoExiste
		}
		return s.audit(tx, id, "", actor.Usuario.ID, "TERMINAL_DESBLOQUEADA", "")
	})
}

// ---------- instalación inicial (línea de comandos, con acceso físico a la base) ----------

// PrimerGerente crea el gerente inicial con un PIN temporal aleatorio. Solo funciona si no hay usuarios.
func (s *Servicio) PrimerGerente(nombre string) (string, error) {
	if s.ModoBOS {
		return "", ErrGestionadoBOS
	}
	nombre = strings.TrimSpace(nombre)
	if n := len([]rune(nombre)); n < 2 || n > 60 {
		return "", ErrNombre
	}
	var pin string
	for {
		n, err := rand.Int(rand.Reader, big.NewInt(10000))
		if err != nil {
			return "", err
		}
		pin = fmt.Sprintf("%04d", n.Int64())
		if validarPIN(pin) == nil {
			break
		}
	}
	err := s.tx(func(tx *sql.Tx) error {
		var c int
		if err := tx.QueryRow(`SELECT count(*) FROM usuarios`).Scan(&c); err != nil {
			return err
		}
		if c > 0 {
			return ErrYaInicializado
		}
		id, n := nuevoID("u"), s.ts()
		if _, err := tx.Exec(`INSERT INTO usuarios(id,nombre,perfil,pin_idx,pin_temporal,activo,creado,actualizado) VALUES(?,?,?,?,1,1,?,?)`,
			id, nombre, string(Gerente), s.pinIdx(pin), n, n); err != nil {
			return err
		}
		return s.audit(tx, "", id, "cli", "USUARIO_CREADO", "GERENTE inicial")
	})
	if err != nil {
		return "", err
	}
	return pin, nil
}

// NuevaTerminal registra una terminal desde la línea de comandos (arranque de una instalación).
func (s *Servicio) NuevaTerminal(nombre, tipo string) (*Terminal, string, error) {
	var t *Terminal
	var clave string
	err := s.tx(func(tx *sql.Tx) (err error) {
		t, clave, err = s.crearTerminal(tx, nombre, tipo, "cli")
		return
	})
	return t, clave, err
}

func jsonPermisos(ps []Permiso) string {
	b, _ := json.Marshal(ps)
	return string(b)
}

// setPermisos arma el conjunto de la sesión desde la lista del perfil. Perfil inexistente, lista vacía o dañada
// = sin ningún permiso (la salida segura es negar).
func setPermisos(js string) map[Permiso]bool {
	var ps []Permiso
	if js == "" || json.Unmarshal([]byte(js), &ps) != nil {
		return map[Permiso]bool{}
	}
	m := make(map[Permiso]bool, len(ps))
	for _, p := range ps {
		m[p] = true
	}
	return m
}

// GuardarPerfil crea o reemplaza los permisos de un perfil (origen "bos" cuando baja del BOS). Los usuarios con ese
// perfil lo ven en su siguiente petición: el permiso es del perfil, no del usuario. Una versión menor o igual a la
// guardada se ignora (la sincronización es idempotente); devuelve si se aplicó.
func (s *Servicio) GuardarPerfil(nombre string, perms []Permiso, version int, origen string) (bool, error) {
	if nombre == "" {
		return false, errors.New("perfil sin nombre")
	}
	var v int
	err := s.db.QueryRow(`SELECT version FROM perfiles WHERE nombre=?`, nombre).Scan(&v)
	if err == nil && version <= v {
		return false, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	_, err = s.db.Exec(`INSERT INTO perfiles(nombre,permisos,version,origen,actualizado) VALUES(?,?,?,?,?)
		ON CONFLICT(nombre) DO UPDATE SET permisos=excluded.permisos,version=excluded.version,origen=excluded.origen,actualizado=excluded.actualizado`,
		nombre, jsonPermisos(perms), version, origen, s.ts())
	return err == nil, err
}
