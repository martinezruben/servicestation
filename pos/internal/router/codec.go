// Package router implementa el transporte del Message Router de Wayne (TCP 3011).
//
// Marco verificado en laboratorio (ejemplo del manual: "00035|5|2||POST|REQ_PUMP_STATUS_ID_003||||^"):
//
//	LLLLL|5|2|usuario|tipo|evento|destino|origen|param|param|...|^
//
// LLLLL = largo en bytes del cuerpo (desde "5|" hasta "^") menos 2.
// Respuestas verificadas (sonda, 3 dic 2026): mismo marco; en RES_* el destino es la dirección del POS vista por el
// Fusion ("192.168.1.2:38350") y el origen el módulo interno ("127.0.0.1:50069"); los eventos EVT_* traen usuario GUEST;
// los parámetros son CLAVE=valor y terminan en "__PP=1".
// Sin verificar: los comandos de escritura (autorizar, limpiar, cambiar precios) y el mensaje de vida.
package router

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Mensaje del Router. Params conserva el texto tal cual ("PM=0", "LID=...").
type Mensaje struct {
	Usuario string
	Tipo    string // POST, SUBSCRIBE, ...
	Evento  string // REQ_PUMP_STATUS_ID_000, EVT_PUMP_..., ...
	Destino string
	Origen  string
	Params  []string
}

var ErrMarco = errors.New("router: marco inválido")

const maxCuerpo = 1 << 20

// Codificar arma el marco con su largo.
func Codificar(m Mensaje) []byte {
	cuerpo := "5|2|" + m.Usuario + "|" + m.Tipo + "|" + m.Evento + "|" + m.Destino + "|" + m.Origen + "|" +
		strings.Join(m.Params, "|") + "|^"
	return []byte(fmt.Sprintf("%05d|%s", len(cuerpo)-2, cuerpo))
}

// Leer lee un marco completo y lo interpreta.
func Leer(r *bufio.Reader) (Mensaje, error) {
	h := make([]byte, 6)
	if _, err := io.ReadFull(r, h); err != nil {
		return Mensaje{}, err
	}
	n, err := strconv.Atoi(string(h[:5]))
	if err != nil || h[5] != '|' || n < 0 || n > maxCuerpo {
		return Mensaje{}, ErrMarco
	}
	cuerpo := make([]byte, n+2)
	if _, err := io.ReadFull(r, cuerpo); err != nil {
		return Mensaje{}, err
	}
	return Interpretar(string(cuerpo))
}

// Interpretar separa los campos de un cuerpo "5|2|usuario|tipo|evento|destino|origen|params...|^".
func Interpretar(cuerpo string) (Mensaje, error) {
	if !strings.HasSuffix(cuerpo, "^") {
		return Mensaje{}, ErrMarco
	}
	campos := strings.Split(strings.TrimSuffix(cuerpo, "^"), "|")
	campos = campos[:len(campos)-1] // lo que queda tras el último "|" antes de "^"
	if len(campos) < 7 {
		return Mensaje{}, ErrMarco
	}
	m := Mensaje{Usuario: campos[2], Tipo: campos[3], Evento: campos[4], Destino: campos[5], Origen: campos[6]}
	if p := campos[7:]; !(len(p) == 1 && p[0] == "") { // sin parámetros el campo va vacío
		m.Params = p
	}
	return m, nil
}
