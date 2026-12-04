// Host maestro simulado: solo lo necesario para probar la sincronización del POS (contratos/sync-host.md).
// Todo en memoria. Uso:
//
//	bin/sim-host -escuchar 127.0.0.1:9000 -clave k1
//	curl -X POST localhost:9000/admin/ordenes -d '{"items":[{"producto":3,"precio":260}]}'            (inmediata)
//	curl -X POST localhost:9000/admin/ordenes -d '{"aplicar_en":"2026-12-04T05:00:00-04:00","items":[...]}'
//	curl -X POST localhost:9000/admin/cancelar/h-1
//	curl localhost:9000/admin/estado
package main

import (
	"crypto/subtle"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type orden struct {
	Seq       int             `json:"seq"`
	ID        string          `json:"id"`
	AplicarEn *time.Time      `json:"aplicar_en,omitempty"`
	Items     json.RawMessage `json:"items"`
	Por       string          `json:"por,omitempty"`
	Estado    string          `json:"estado"` // último reportado por el POS
	Motivo    string          `json:"motivo,omitempty"`
}

type host struct {
	mu        sync.Mutex
	clave     string
	estacion  string
	ordenes   []*orden
	cancelar  []string
	ultimaSol map[string]any
	ultimaVez time.Time
	intervalo int
	// turnos cerrados recibidos, por id (idempotente), y los abiertos que informó el POS en su último ciclo
	turnos      map[string]json.RawMessage
	ordenTurnos []string
	abiertos    json.RawMessage
	// directorio de usuarios del BOS simulado: perfiles y usuarios con número de secuencia (cursor)
	perfiles, usuarios, terminales []item
	rechazosDir                    json.RawMessage
	auditoria                      []json.RawMessage // eventos de acceso recibidos (dedupe por id)
	auditoriaIDs                   map[int64]bool
	ackAuditoria                   int64
	registradas                    map[string]string // id de terminal → hash de la clave que generó el POS al registrarla
}

type item struct {
	Seq int
	Raw json.RawMessage
}

// desde devuelve los elementos con secuencia mayor al cursor y el nuevo cursor.
func desde(xs []item, cursor string) ([]json.RawMessage, string) {
	c, _ := strconv.Atoi(cursor)
	out, max := []json.RawMessage{}, c
	for _, x := range xs {
		if x.Seq > c {
			out = append(out, x.Raw)
			if x.Seq > max {
				max = x.Seq
			}
		}
	}
	return out, strconv.Itoa(max)
}

func (h *host) sync(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+h.clave)) != 1 {
		http.Error(w, "no autorizado", 401)
		return
	}
	var s struct {
		Estacion   string `json:"estacion"`
		Cursor     string `json:"cursor"`
		Resultados []struct {
			OrdenID string `json:"orden_id"`
			Estado  string `json:"estado"`
			Motivo  string `json:"motivo"`
		} `json:"resultados"`
		TurnosCerrados   []json.RawMessage `json:"turnos_cerrados"`
		TurnosAbiertos   json.RawMessage   `json:"turnos_abiertos"`
		CatalogoPermisos int               `json:"catalogo_permisos"`
		CursorPerfiles   string            `json:"cursor_perfiles"`
		CursorUsuarios   string            `json:"cursor_usuarios"`
		CursorTerminales string            `json:"cursor_terminales"`
		Auditoria        []json.RawMessage `json:"auditoria"`
		Rechazos         json.RawMessage   `json:"directorio_rechazos"`
		// terminales registradas en el POS con código: llega el hash de la clave, nunca la clave
		TerminalesRegistradas []struct {
			ID          string `json:"id"`
			ClaveHash   string `json:"clave_hash"`
			Dispositivo string `json:"dispositivo"`
			IP          string `json:"ip"`
		} `json:"terminales_registradas"`
		CambiosPIN []struct {
			UsuarioID   string `json:"usuario_id"`
			PinIdx      string `json:"pin_idx"`
			BaseVersion int    `json:"base_version"`
		} `json:"cambios_pin"`
	}
	var crudo map[string]any
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(body).Decode(&crudo); err != nil {
		http.Error(w, "json", 400)
		return
	}
	b, _ := json.Marshal(crudo)
	json.Unmarshal(b, &s)
	if s.Estacion != h.estacion {
		http.Error(w, "estación no coincide con la clave", 403)
		return
	}
	cursor, _ := strconv.Atoi(s.Cursor)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ultimaSol, h.ultimaVez = crudo, time.Now()
	ack := []map[string]string{}
	for _, res := range s.Resultados {
		for _, o := range h.ordenes {
			if o.ID == res.OrdenID {
				o.Estado, o.Motivo = res.Estado, res.Motivo
				ack = append(ack, map[string]string{"orden_id": res.OrdenID, "estado": res.Estado})
			}
		}
	}
	// turnos cerrados: se guardan por id (repetir no duplica) y se confirman todos los recibidos
	ackTurnos := []string{}
	for _, raw := range s.TurnosCerrados {
		var t struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &t) != nil || t.ID == "" {
			continue
		}
		if _, ya := h.turnos[t.ID]; !ya {
			h.turnos[t.ID] = raw
			h.ordenTurnos = append(h.ordenTurnos, t.ID)
		}
		ackTurnos = append(ackTurnos, t.ID)
	}
	h.abiertos = s.TurnosAbiertos
	resp := map[string]any{}
	if s.CatalogoPermisos > 0 { // el POS está en modo BOS: pide el directorio
		// auditoría de accesos: se guarda por id (repetir no duplica) y se confirma hasta el último recibido
		for _, raw := range s.Auditoria {
			var e struct {
				ID int64 `json:"id"`
			}
			if json.Unmarshal(raw, &e) != nil || e.ID <= 0 {
				continue
			}
			if !h.auditoriaIDs[e.ID] {
				h.auditoriaIDs[e.ID] = true
				h.auditoria = append(h.auditoria, raw)
			}
			if e.ID > h.ackAuditoria {
				h.ackAuditoria = e.ID
			}
		}
		resp["ack_auditoria"] = h.ackAuditoria
		// cambios de PIN hechos en el POS: se aceptan solo si parten de la versión vigente (si no, el BOS gana)
		acks := []map[string]any{}
		for _, cp := range s.CambiosPIN {
			acks = append(acks, h.cambioPIN(cp.UsuarioID, cp.PinIdx, cp.BaseVersion))
		}
		resp["ack_pin"] = acks
		ackT := []map[string]string{}
		for _, tr := range s.TerminalesRegistradas {
			h.registradas[tr.ID] = tr.ClaveHash
			ackT = append(ackT, map[string]string{"id": tr.ID, "clave_hash": tr.ClaveHash})
		}
		resp["ack_terminales"] = ackT
		resp["perfiles"], resp["cursor_perfiles"] = desde(h.perfiles, s.CursorPerfiles)
		resp["usuarios"], resp["cursor_usuarios"] = desde(h.usuarios, s.CursorUsuarios)
		resp["terminales"], resp["cursor_terminales"] = desde(h.terminales, s.CursorTerminales)
		if len(s.Rechazos) > 2 {
			h.rechazosDir = s.Rechazos
		}
	}
	nuevas, max := []*orden{}, cursor
	for _, o := range h.ordenes {
		if o.Seq > cursor {
			nuevas = append(nuevas, o)
			if o.Seq > max {
				max = o.Seq
			}
		}
	}
	cancelar := h.cancelar
	for k, v := range map[string]any{"cursor": strconv.Itoa(max), "ordenes": nuevas, "cancelar": cancelar, "ack": ack, "ack_turnos": ackTurnos,
		"intervalo_seg": h.intervalo, "hora_host": time.Now().UTC()} {
		resp[k] = v
	}
	json.NewEncoder(w).Encode(resp)
}

func (h *host) admin(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/admin/ordenes":
		var o orden
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&o); err != nil || len(o.Items) == 0 {
			http.Error(w, "se necesita items", 400)
			return
		}
		o.Seq = len(h.ordenes) + 1
		if o.ID == "" {
			o.ID = fmt.Sprintf("h-%d", o.Seq)
		}
		o.Estado = "PENDIENTE_DE_ENTREGA"
		h.ordenes = append(h.ordenes, &o)
		json.NewEncoder(w).Encode(o)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/admin/cancelar/"):
		h.cancelar = append(h.cancelar, strings.TrimPrefix(r.URL.Path, "/admin/cancelar/"))
		fmt.Fprintln(w, "ok")
	case r.Method == http.MethodPost && (r.URL.Path == "/admin/perfiles" || r.URL.Path == "/admin/usuarios" || r.URL.Path == "/admin/terminales"):
		// publica un perfil ({nombre,permisos,version}) o un usuario ({id,nombre,perfil,activo,version,pin}) del BOS simulado
		var raw json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&raw); err != nil || len(raw) < 2 {
			http.Error(w, "json", 400)
			return
		}
		switch r.URL.Path {
		case "/admin/perfiles":
			h.perfiles = append(h.perfiles, item{len(h.perfiles) + 1, raw})
		case "/admin/terminales":
			// {id,nombre,tipo,activa,ip,dispositivo,version} (sin clave: se registra en el POS con un código de 6 dígitos)
			// o, como antes, con clave_hash (el BOS genera la clave y envía solo su hash)
			h.terminales = append(h.terminales, item{len(h.terminales) + 1, raw})
		default:
			h.usuarios = append(h.usuarios, item{len(h.usuarios) + 1, raw})
		}
		fmt.Fprintln(w, "ok")
	case r.Method == http.MethodGet && r.URL.Path == "/admin/estado":
		cerrados := []json.RawMessage{}
		for _, id := range h.ordenTurnos {
			cerrados = append(cerrados, h.turnos[id])
		}
		json.NewEncoder(w).Encode(map[string]any{"ordenes": h.ordenes, "turnos_cerrados": cerrados, "turnos_abiertos": h.abiertos, "directorio_rechazos": h.rechazosDir, "auditoria": h.auditoria, "perfiles": raws(h.perfiles), "usuarios": raws(h.usuarios), "terminales": raws(h.terminales), "terminales_registradas": h.registradas,
			"ultima_solicitud": h.ultimaSol, "hace_seg": int(time.Since(h.ultimaVez).Seconds())})
	default:
		http.NotFound(w, r)
	}
}

func nuevo(clave, estacion string, intervalo int) http.Handler {
	h := &host{clave: clave, estacion: estacion, intervalo: intervalo, turnos: map[string]json.RawMessage{}, auditoriaIDs: map[int64]bool{}, registradas: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sync", h.sync)
	mux.HandleFunc("/admin/", h.admin)
	return mux
}

func main() {
	dir := flag.String("escuchar", "127.0.0.1:9000", "dirección")
	clave := flag.String("clave", "", "clave de la estación (obligatoria)")
	estacion := flag.String("estacion", "EST01", "id de la estación")
	intervalo := flag.Int("intervalo", 30, "intervalo_seg que se le pide al POS")
	flag.Parse()
	if *clave == "" {
		log.Fatal("falta -clave")
	}
	log.Printf("host simulado en %s (estación %s)", *dir, *estacion)
	log.Fatal((&http.Server{Addr: *dir, Handler: nuevo(*clave, *estacion, *intervalo), ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}

// cambioPIN aplica un cambio de PIN subido por el POS. Devuelve el ack.
func (h *host) cambioPIN(id, idx string, base int) map[string]any {
	ack := map[string]any{"usuario_id": id, "pin_idx": idx, "aceptado": false, "version": 0}
	var vigente map[string]any
	for i := len(h.usuarios) - 1; i >= 0 && vigente == nil; i-- {
		var m map[string]any
		if json.Unmarshal(h.usuarios[i].Raw, &m) == nil && m["id"] == id {
			vigente = m
		}
	}
	if vigente == nil {
		return ack
	}
	pin, _ := vigente["pin"].(map[string]any)
	pv, _ := pin["version"].(float64)
	if pin == nil || int(pv) != base {
		ack["version"] = int(pv) // conflicto: el POS recibirá el PIN vigente del BOS por el directorio
		return ack
	}
	uv, _ := vigente["version"].(float64)
	vigente["pin"] = map[string]any{"idx": idx, "version": int(pv) + 1, "temporal": false}
	vigente["version"] = int(uv) + 1
	raw, _ := json.Marshal(vigente)
	h.usuarios = append(h.usuarios, item{len(h.usuarios) + 1, raw})
	ack["aceptado"], ack["version"] = true, int(pv)+1
	return ack
}

func raws(xs []item) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(xs))
	for _, x := range xs {
		out = append(out, x.Raw)
	}
	return out
}
