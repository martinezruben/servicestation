package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"estacion/pos/internal/acceso"
	"estacion/pos/internal/almacen"
	"estacion/pos/internal/reporte"
	"estacion/pos/internal/servicio"
	"estacion/pos/internal/sincronizacion"
	"estacion/pos/internal/tg"
	"estacion/pos/internal/venta"
)

type ventaJSON struct {
	ID          string    `json:"id"`
	Cara        int       `json:"cara"`
	Estado      string    `json:"estado"`
	FormaPago   string    `json:"forma_pago"`
	Monto       float64   `json:"monto"`
	Volumen     float64   `json:"volumen"`
	Precio      float64   `json:"precio"`
	LecturaIni  float64   `json:"lectura_inicial"`
	LecturaFin  float64   `json:"lectura_final"`
	Anomalia    string    `json:"anomalia,omitempty"`
	Producto    int       `json:"producto"`
	MontoPedido float64   `json:"monto_pedido"` // preautorizado
	Creada      time.Time `json:"creada"`
}

func aJSON(v *almacen.Venta) ventaJSON {
	return ventaJSON{v.ID, v.Cara, string(v.Estado), v.FormaPago, v.Monto, v.Volumen, v.Precio, v.LecturaIni, v.LecturaFin, v.Anomalia, v.Producto, v.MontoPedido, v.Creada}
}

func responder(w http.ResponseWriter, code int, x any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(x)
}

func fallo(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	var et venta.ErrTransicion
	var bl acceso.ErrBloqueada
	switch {
	case errors.As(err, &bl):
		code = http.StatusTooManyRequests
		w.Header().Set("Retry-After", strconv.Itoa(int(time.Until(bl.Hasta).Seconds())+1))
	case errors.Is(err, acceso.ErrNoAutenticado), errors.Is(err, acceso.ErrCredenciales), errors.Is(err, acceso.ErrTerminalInvalida):
		code = http.StatusUnauthorized
	case errors.Is(err, acceso.ErrSinPermiso), errors.Is(err, acceso.ErrIPNoCoincide):
		code = http.StatusForbidden
	case errors.Is(err, acceso.ErrDispositivoDesconocido):
		code = http.StatusNotFound
	case errors.Is(err, acceso.ErrCodigoInvalido):
		code = http.StatusUnauthorized
	case errors.Is(err, acceso.ErrSinDispositivo):
		code = http.StatusConflict
	case errors.Is(err, acceso.ErrGestionadoBOS):
		code = http.StatusForbidden
	case errors.Is(err, acceso.ErrNoExiste), errors.Is(err, almacen.ErrNoExiste), errors.Is(err, almacen.ErrSinTurno):
		code = http.StatusNotFound
	case errors.Is(err, acceso.ErrPINEnUso), errors.Is(err, acceso.ErrNombreEnUso), errors.Is(err, acceso.ErrAutoModificacion),
		errors.Is(err, almacen.ErrCaraOcupada), errors.Is(err, servicio.ErrEstado), errors.As(err, &et):
		code = http.StatusConflict
	case errors.Is(err, servicio.ErrOrdenEstado), errors.Is(err, almacen.ErrTransicionOrden), errors.Is(err, almacen.ErrTurnoPendiente), errors.Is(err, almacen.ErrTurnoCerrado),
		errors.Is(err, almacen.ErrTurnoRequerido), errors.Is(err, almacen.ErrTurnoAbierto), errors.Is(err, almacen.ErrCaraNoAsignada),
		errors.Is(err, almacen.ErrCaraEnOtroTurno), errors.Is(err, almacen.ErrCaraConVentas),
		errors.Is(err, almacen.ErrHuerfanasPendientes), errors.Is(err, almacen.ErrYaResuelta):
		code = http.StatusConflict
	case errors.Is(err, almacen.ErrCarasInvalidas), errors.Is(err, almacen.ErrMotivoInvalido), errors.Is(err, almacen.ErrNotaCorta):
		code = http.StatusBadRequest
	case errors.Is(err, servicio.ErrNombreProducto):
		code = http.StatusBadRequest
	case errors.Is(err, servicio.ErrFCCDesconectado):
		code = http.StatusServiceUnavailable
	}
	body := map[string]any{"error": err.Error()}
	if errors.Is(err, acceso.ErrGestionadoBOS) {
		body["codigo"] = "GESTIONADO_POR_BOS"
	}
	if errors.As(err, &bl) {
		body["bloqueada_hasta"] = bl.Hasta
	}
	switch {
	case errors.Is(err, acceso.ErrIPNoCoincide):
		body["codigo"] = "IP_NO_COINCIDE"
	case errors.Is(err, acceso.ErrDispositivoDesconocido):
		body["codigo"] = "TERMINAL_NO_DADA_DE_ALTA"
	case errors.Is(err, acceso.ErrCodigoInvalido):
		body["codigo"] = "CODIGO_INVALIDO"
	case errors.Is(err, acceso.ErrSinDispositivo):
		body["codigo"] = "SIN_DISPOSITIVO"
	}
	responder(w, code, body)
}

type api struct {
	svc *servicio.Servicio
	acc *acceso.Servicio
	tk  *ticketsWS
	// sync da el estado de la sincronización con el host; nil si el POS es autónomo
	sync    func() sincronizacion.Estado
	tanques func() tg.Estado
}

type manejador func(http.ResponseWriter, *http.Request, *acceso.Sesion)

// ipDe es la dirección desde la que llega la petición (el POS no va detrás de un proxy).
func ipDe(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

func token(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// protegido exige sesión válida (token + clave de la terminal). Con PIN temporal solo deja pasar
// las rutas marcadas permitirTemporal. perm vacío = basta con estar autenticado.
func (a *api) protegido(perm acceso.Permiso, permitirTemporal bool, h manejador) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := a.acc.VerificarOrigen(r.Header.Get("X-Terminal-Key"), ipDe(r)); err != nil {
			fallo(w, err)
			return
		}
		ses, err := a.acc.Autenticar(r.Header.Get("X-Terminal-Key"), token(r))
		if err != nil {
			fallo(w, err)
			return
		}
		if ses.Usuario.PinTemporal && !permitirTemporal {
			responder(w, http.StatusForbidden, map[string]string{"error": "debe cambiar el PIN antes de continuar", "codigo": "PIN_TEMPORAL"})
			return
		}
		if perm != "" && !ses.Tiene(perm) {
			fallo(w, acceso.ErrSinPermiso)
			return
		}
		h(w, r, ses)
	}
}

func leerJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if err := dec.Decode(dst); err != nil {
		responder(w, 400, map[string]string{"error": "json inválido"})
		return false
	}
	return true
}

type sesionJSON struct {
	Token       string           `json:"token,omitempty"`
	Usuario     acceso.Usuario   `json:"usuario"`
	Terminal    string           `json:"terminal"`
	Permisos    []acceso.Permiso `json:"permisos"`
	PinTemporal bool             `json:"pin_temporal"`
}

func aSesion(tok string, s *acceso.Sesion) sesionJSON {
	return sesionJSON{tok, s.Usuario, s.TerminalID, s.ListaPermisos(), s.Usuario.PinTemporal}
}

// operadorAsignable: el supervisor solo asigna a usuarios activos que él puede ver (el asistente, operarios y él mismo).
func (a *api) operadorAsignable(ses *acceso.Sesion, id string) error {
	us, err := a.acc.Usuarios(ses)
	if err != nil {
		return err
	}
	for _, u := range us {
		if u.ID == id && u.Activo {
			return nil
		}
	}
	return acceso.ErrNoExiste
}

// ventaVisible: quien no puede ver todas, solo ve las suyas; las ajenas responden 404.
func ventaVisible(ses *acceso.Sesion, v *almacen.Venta) bool {
	return ses.Tiene(acceso.VentaVerTodas) || v.Operador == ses.Usuario.ID
}

// opcionAPI ajusta la API según cómo se arrancó el POS (p. ej. con sincronización al host).
type opcionAPI func(*api)

func conSync(f func() sincronizacion.Estado) opcionAPI { return func(a *api) { a.sync = f } }

func conTanques(f func() tg.Estado) opcionAPI { return func(a *api) { a.tanques = f } }

func nuevaAPI(svc *servicio.Servicio, acc *acceso.Servicio, opts ...opcionAPI) http.Handler {
	a := &api{svc: svc, acc: acc, tk: &ticketsWS{}}
	for _, o := range opts {
		o(a)
	}
	mux := http.NewServeMux()
	montarPanel(mux)

	mux.HandleFunc("GET /v1/estado", func(w http.ResponseWriter, r *http.Request) {
		responder(w, 200, map[string]any{"fusion_conectado": svc.Conectado(), "modo_bos": acc.ModoBOS})
	})

	// --- sesión ---
	mux.HandleFunc("POST /v1/sesion", func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			PIN string `json:"pin"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		if err := acc.VerificarOrigen(r.Header.Get("X-Terminal-Key"), ipDe(r)); err != nil {
			fallo(w, err)
			return
		}
		tok, ses, err := acc.Login(r.Header.Get("X-Terminal-Key"), p.PIN)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 201, aSesion(tok, ses))
	})
	mux.HandleFunc("GET /v1/sesion", a.protegido("", true, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		responder(w, 200, aSesion("", ses))
	}))
	mux.HandleFunc("DELETE /v1/sesion", a.protegido("", true, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		if err := acc.Logout(ses); err != nil {
			fallo(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /v1/sesion/pin", a.protegido("", true, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			Actual string `json:"pin_actual"`
			Nuevo  string `json:"pin_nuevo"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		if err := acc.CambiarPIN(ses, p.Actual, p.Nuevo); err != nil {
			fallo(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	// --- usuarios ---
	mux.HandleFunc("GET /v1/usuarios", a.protegido(acceso.UsuariosVer, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		l, err := acc.Usuarios(ses)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, l)
	}))
	mux.HandleFunc("POST /v1/usuarios", a.protegido(acceso.UsuariosAdministrar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			Nombre string        `json:"nombre"`
			Perfil acceso.Perfil `json:"perfil"`
			PIN    string        `json:"pin"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		u, err := acc.CrearUsuario(ses, p.Nombre, p.Perfil, p.PIN)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 201, u)
	}))
	mux.HandleFunc("PATCH /v1/usuarios/{id}", a.protegido(acceso.UsuariosAdministrar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			Nombre *string        `json:"nombre"`
			Perfil *acceso.Perfil `json:"perfil"`
			Activo *bool          `json:"activo"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		u, err := acc.ActualizarUsuario(ses, r.PathValue("id"), acceso.Cambios{Nombre: p.Nombre, Perfil: p.Perfil, Activo: p.Activo})
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, u)
	}))
	mux.HandleFunc("POST /v1/usuarios/{id}/pin", a.protegido(acceso.UsuariosResetPIN, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			PIN string `json:"pin"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		if err := acc.ResetPIN(ses, r.PathValue("id"), p.PIN); err != nil {
			fallo(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	// --- terminales ---
	mux.HandleFunc("GET /v1/terminales", a.protegido(acceso.TerminalesVer, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		l, err := acc.Terminales(ses)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, l)
	}))
	mux.HandleFunc("POST /v1/terminales", a.protegido(acceso.TerminalesAdministrar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			Nombre string `json:"nombre"`
			Tipo   string `json:"tipo"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		t, clave, err := acc.CrearTerminal(ses, p.Nombre, p.Tipo)
		if err != nil {
			fallo(w, err)
			return
		}
		// la clave solo se muestra aquí
		responder(w, 201, map[string]any{"terminal": t, "clave": clave})
	}))
	// "Registrar esta terminal" (panel): genera el código de 6 dígitos que se teclea en la terminal
	mux.HandleFunc("POST /v1/terminales/{id}/codigo", a.protegido(acceso.TerminalesAdministrar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		codigo, vence, err := acc.GenerarCodigo(ses, r.PathValue("id"))
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 201, map[string]any{"codigo": codigo, "vence": vence, "vence_en_s": int(acceso.CodigoVida / time.Second)})
	}))
	// La terminal completa el registro: sin sesión (todavía no tiene clave); lo limita el código, sus 5 intentos y la IP del BOS.
	mux.HandleFunc("POST /v1/terminales/registro", func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Dispositivo string `json:"dispositivo"`
			Codigo      string `json:"codigo"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		t, clave, err := acc.Registrar(strings.TrimSpace(p.Dispositivo), ipDe(r), p.Codigo)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 201, map[string]any{"terminal": t, "clave": clave}) // la clave solo se muestra aquí
	})
	mux.HandleFunc("PATCH /v1/terminales/{id}", a.protegido(acceso.TerminalesAdministrar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			Activa bool `json:"activa"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		if err := acc.ActivarTerminal(ses, r.PathValue("id"), p.Activa); err != nil {
			fallo(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /v1/terminales/{id}/desbloqueo", a.protegido(acceso.TerminalesDesbloquear, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		if err := acc.DesbloquearTerminal(ses, r.PathValue("id")); err != nil {
			fallo(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	// --- ventas: operador y terminal salen de la sesión, no del cuerpo ---
	mux.HandleFunc("GET /v1/caras", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		cs, err := svc.Caras()
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, map[string]any{"caras": cs})
	}))
	mux.HandleFunc("GET /v1/precios", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		ps, err := svc.Precios()
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, map[string]any{"precios": ps})
	}))
	// El cambio manual pasa por el mismo camino que el del host: orden inmediata de origen "local".
	// El precio de lista solo cambia cuando el Fusion confirma, así que responde 202.
	mux.HandleFunc("PUT /v1/precios/{producto}", a.protegido(acceso.PreciosCambiar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		prod, err := strconv.Atoi(r.PathValue("producto"))
		if err != nil {
			responder(w, 400, map[string]string{"error": "producto inválido"})
			return
		}
		var p struct {
			Nombre string  `json:"nombre"`
			Precio float64 `json:"precio"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		if p.Nombre == "" {
			responder(w, 400, map[string]string{"error": "falta el nombre del producto"})
			return
		}
		o, _, err := svc.RecibirOrden(servicio.PedidoOrden{Origen: "local", Por: ses.Usuario.ID,
			Items: []almacen.ItemPrecio{{Producto: prod, Nombre: p.Nombre, Precio: p.Precio}}})
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 202, o)
	}))
	// Nombre que el POS muestra para un producto del Fusion (el Fusion solo da el número); no cambia el precio.
	mux.HandleFunc("PATCH /v1/precios/{producto}", a.protegido(acceso.PreciosCambiar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		prod, err := strconv.Atoi(r.PathValue("producto"))
		if err != nil {
			responder(w, 400, map[string]string{"error": "producto inválido"})
			return
		}
		var p struct {
			Nombre string `json:"nombre"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		if err := svc.NombrarProducto(prod, p.Nombre); err != nil {
			fallo(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /v1/precios/ordenes", a.protegido(acceso.PreciosCambiar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			ID        string               `json:"id"`
			AplicarEn *time.Time           `json:"aplicar_en"` // RFC 3339 con zona; vacío = inmediato
			Items     []almacen.ItemPrecio `json:"items"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		o, existia, err := svc.RecibirOrden(servicio.PedidoOrden{ID: p.ID, Items: p.Items, AplicarEn: p.AplicarEn, Origen: "host", Por: ses.Usuario.ID})
		if err != nil {
			fallo(w, err)
			return
		}
		code := 201
		if existia {
			code = 200
		}
		responder(w, code, o)
	}))
	mux.HandleFunc("GET /v1/precios/ordenes", a.protegido(acceso.PreciosCambiar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		lim, _ := strconv.Atoi(r.URL.Query().Get("limite"))
		os_, err := svc.Ordenes(r.URL.Query().Get("estado"), lim)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, map[string]any{"ordenes": os_})
	}))
	mux.HandleFunc("GET /v1/precios/ordenes/{id}", a.protegido(acceso.PreciosCambiar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		o, err := svc.Orden(r.PathValue("id"))
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, o)
	}))
	mux.HandleFunc("DELETE /v1/precios/ordenes/{id}", a.protegido(acceso.PreciosCambiar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		o, err := svc.CancelarOrden(r.PathValue("id"))
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, o)
	}))
	mux.HandleFunc("GET /v1/ventas", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		q := r.URL.Query()
		f := almacen.Filtro{Estado: venta.Estado(q.Get("estado"))}
		f.Cara, _ = strconv.Atoi(q.Get("cara"))
		f.Limite, _ = strconv.Atoi(q.Get("limite"))
		// quien no ve todas solo lista las suyas; "operador" solo lo respeta quien supervisa
		if ses.Tiene(acceso.VentaVerTodas) {
			f.Operador = q.Get("operador")
		} else {
			f.Operador = ses.Usuario.ID
		}
		vs, err := svc.Listar(f)
		if err != nil {
			fallo(w, err)
			return
		}
		out := make([]ventaJSON, len(vs))
		for i, v := range vs {
			out[i] = aJSON(v)
		}
		responder(w, 200, map[string]any{"ventas": out})
	}))
	// --- lecturas de solo lectura para el panel ---
	mux.HandleFunc("GET /v1/totales", a.protegido(acceso.ReportesTurno, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		ts, err := svc.Totales()
		if err != nil {
			fallo(w, err)
			return
		}
		out := make([]map[string]any, len(ts))
		for i, t := range ts {
			out[i] = map[string]any{"cara": t.Dispositivo, "manguera": t.Manguera, "volumen": t.Volumen, "monto": t.Monto}
		}
		responder(w, 200, map[string]any{"leido": time.Now().UTC(), "totales": out})
	}))
	mux.HandleFunc("GET /v1/sync", a.protegido(acceso.ReportesTurno, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		if a.sync == nil {
			responder(w, 200, sincronizacion.Estado{})
			return
		}
		responder(w, 200, a.sync())
	}))
	mux.HandleFunc("GET /v1/tanques", a.protegido(acceso.ReportesTurno, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		if a.tanques == nil {
			responder(w, 200, tg.Estado{Tanques: []tg.Tanque{}})
			return
		}
		responder(w, 200, a.tanques())
	}))
	mux.HandleFunc("GET /v1/configuracion", a.protegido(acceso.ConfigEditar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		out := map[string]any{"fusion_conectado": svc.Conectado(), "modo_bos": acc.ModoBOS}
		if cs, err := svc.Caras(); err == nil {
			out["caras"] = len(cs)
		}
		if ts, err := svc.Totales(); err == nil {
			mang := map[int]int{}
			for _, t := range ts {
				mang[t.Dispositivo]++
			}
			por := map[int]int{}
			for _, n := range mang {
				por[n]++
			}
			out["mangueras_por_cara"] = por // {nº de mangueras: cuántas caras}
			out["mangueras"] = len(ts)
		}
		if ps, err := svc.Precios(); err == nil {
			out["productos"] = ps
		}
		responder(w, 200, out)
	}))
	// Reporte de ventas cobradas (CERRADA) por rango de fechas locales y agrupación; json o csv.
	mux.HandleFunc("GET /v1/reportes/ventas", a.protegido(acceso.ReportesTodos, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		q := r.URL.Query()
		hoy := time.Now().In(time.FixedZone("RD", -4*3600)).Format("2006-01-02")
		desde, hasta := q.Get("desde"), q.Get("hasta")
		if desde == "" {
			desde = hoy
		}
		if hasta == "" {
			hasta = desde
		}
		agrupar := q.Get("agrupar")
		if agrupar == "" {
			agrupar = "combustible"
		}
		nombres := map[string]string{}
		if us, err := acc.Usuarios(ses); err == nil {
			for _, u := range us {
				nombres[u.ID] = u.Nombre
			}
		}
		rep, err := svc.ReporteVentas(desde, hasta, agrupar, func(id string) string { return nombres[id] })
		if err != nil {
			fallo(w, err)
			return
		}
		if q.Get("formato") == "csv" {
			escribirCSV(w, rep)
			return
		}
		responder(w, 200, rep)
	}))
	mux.HandleFunc("GET /v1/ventas/ultima", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		vs, err := svc.Listar(almacen.Filtro{Operador: ses.Usuario.ID, Limite: 1}) // la última del propio usuario
		if err != nil {
			fallo(w, err)
			return
		}
		if len(vs) == 0 {
			fallo(w, almacen.ErrNoExiste)
			return
		}
		responder(w, 200, aJSON(vs[0]))
	}))
	mux.HandleFunc("POST /v1/eventos/ticket", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		t := a.tk.nuevo(r.Header.Get("X-Terminal-Key"), token(r))
		responder(w, 200, map[string]any{"ticket": t, "vence_en_s": int(ticketWSVida / time.Second)})
	}))
	// GET /v1/eventos: con cabeceras (terminales) o con ?ticket= (navegador, que no puede mandar cabeceras en un WebSocket)
	eventos := a.protegido("", false, a.eventosWS)
	mux.HandleFunc("GET /v1/eventos", func(w http.ResponseWriter, r *http.Request) {
		if t := r.URL.Query().Get("ticket"); t != "" {
			clave, tok, ok := a.tk.canjear(t)
			if !ok {
				responder(w, 401, map[string]string{"error": "ticket inválido o vencido"})
				return
			}
			r.Header.Set("X-Terminal-Key", clave)
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		eventos(w, r)
	})
	mux.HandleFunc("POST /v1/ventas", a.protegido(acceso.VentaCrear, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			RequestID string  `json:"request_id"`
			Cara      int     `json:"cara"`
			Producto  int     `json:"producto"`
			FormaPago string  `json:"forma_pago"`
			Monto     float64 `json:"monto"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		v, err := svc.CrearVenta(servicio.Pedido{RequestID: p.RequestID, Cara: p.Cara, Producto: p.Producto, FormaPago: p.FormaPago, Monto: p.Monto,
			Operador: ses.Usuario.ID, Terminal: ses.TerminalID, ExigirTurno: true})
		if err != nil {
			fallo(w, err)
			return
		}
		if v.Operador != ses.Usuario.ID { // request_id reutilizado por otro usuario
			fallo(w, almacen.ErrNoExiste)
			return
		}
		responder(w, 201, aJSON(v))
	}))
	mux.HandleFunc("GET /v1/ventas/{id}", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		v, err := svc.Obtener(r.PathValue("id"))
		if err == nil && !ventaVisible(ses, v) {
			err = almacen.ErrNoExiste
		}
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, aJSON(v))
	}))
	mux.HandleFunc("DELETE /v1/ventas/{id}", a.protegido(acceso.VentaCrear, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		v, err := svc.Obtener(r.PathValue("id"))
		if err == nil && !ventaVisible(ses, v) {
			err = almacen.ErrNoExiste
		}
		if err == nil {
			v, err = svc.Cancelar(v.ID)
		}
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, aJSON(v))
	}))
	mux.HandleFunc("POST /v1/ventas/{id}/cobro", a.protegido(acceso.VentaCobrar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		v, err := svc.Obtener(r.PathValue("id"))
		if err == nil && !ventaVisible(ses, v) {
			err = almacen.ErrNoExiste
		}
		if err == nil {
			v, err = svc.Cobrar(v.ID)
		}
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, aJSON(v))
	}))
	mux.HandleFunc("GET /v1/turnos/actual", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		t, err := svc.TurnoActual(ses.Usuario.ID)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, t)
	}))
	mux.HandleFunc("POST /v1/turnos", a.protegido(acceso.VentaCrear, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			Caras    []int  `json:"caras"`
			Operador string `json:"operador"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		op, term := ses.Usuario.ID, ses.TerminalID
		if p.Operador != "" && p.Operador != op { // un supervisor abre el turno de un operador
			if !ses.Tiene(acceso.TurnosAsignar) {
				fallo(w, acceso.ErrSinPermiso)
				return
			}
			if err := a.operadorAsignable(ses, p.Operador); err != nil {
				fallo(w, err)
				return
			}
			op, term = p.Operador, ""
		}
		t, err := svc.AbrirTurno(op, term, p.Caras)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 201, t)
	}))
	mux.HandleFunc("PUT /v1/turnos/actual/caras", a.protegido(acceso.VentaCrear, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			Caras []int `json:"caras"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		t, err := svc.CambiarCaras(ses.Usuario.ID, p.Caras)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, t)
	}))
	mux.HandleFunc("PUT /v1/turnos/{id}/caras", a.protegido(acceso.TurnosAsignar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			Caras []int `json:"caras"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		tu, err := svc.Turno(r.PathValue("id"))
		if err == nil && tu.Estado != almacen.TurnoAbierto {
			err = almacen.ErrTurnoCerrado
		}
		if err == nil {
			err = a.operadorAsignable(ses, tu.Operador)
		}
		if err == nil {
			tu, err = svc.CambiarCaras(tu.Operador, p.Caras)
		}
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, tu)
	}))
	// Reporte imprimible (texto a 32 columnas). {id} puede ser "actual": el turno abierto del usuario (parcial).
	mux.HandleFunc("GET /v1/turnos/{id}/cuadre", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		id := r.PathValue("id")
		if id == "actual" {
			tu, err := svc.TurnoActual(ses.Usuario.ID)
			if err != nil {
				fallo(w, err)
				return
			}
			id = tu.ID
		}
		c, err := svc.CuadreTurno(id)
		if err == nil && c.Turno.Operador != ses.Usuario.ID && !ses.Tiene(acceso.ReportesTurno) {
			err = almacen.ErrNoExiste // el turno de otro no se revela
		}
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, c)
	}))
	mux.HandleFunc("GET /v1/turnos/{id}/reporte", a.protegido("", false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var tu *almacen.Turno
		var err error
		if id := r.PathValue("id"); id == "actual" {
			tu, err = svc.TurnoActual(ses.Usuario.ID)
		} else {
			tu, err = svc.Turno(id)
			if err == nil && tu.Operador != ses.Usuario.ID && !ses.Tiene(acceso.ReportesTurno) {
				err = almacen.ErrNoExiste // el turno de otro no se revela
			}
		}
		if err != nil {
			fallo(w, err)
			return
		}
		nombre := tu.Operador
		if tu.Operador == ses.Usuario.ID {
			nombre = ses.Usuario.Nombre
		} else if us, err := a.acc.Usuarios(ses); err == nil {
			for _, u := range us {
				if u.ID == tu.Operador {
					nombre = u.Nombre
				}
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(reporte.Turno(tu, nombre, "", reporte.Zona())))
	}))
	mux.HandleFunc("GET /v1/huerfanas", a.protegido(acceso.HuerfanasResolver, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		q := r.URL.Query()
		lim, _ := strconv.Atoi(q.Get("limite"))
		hs, err := svc.Huerfanas(q.Get("estado"), lim)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, map[string]any{"huerfanas": hs})
	}))
	mux.HandleFunc("POST /v1/huerfanas/{id}/resolucion", a.protegido(acceso.HuerfanasResolver, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			fallo(w, almacen.ErrNoExiste)
			return
		}
		var p struct {
			Motivo string `json:"motivo"`
			Nota   string `json:"nota"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		if err := svc.ResolverHuerfana(id, p.Motivo, p.Nota, ses.Usuario.ID); err != nil {
			fallo(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /v1/turnos/actual/cierre", a.protegido(acceso.VentaCobrar, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		var p struct {
			EfectivoContado *float64 `json:"efectivo_contado"`
		}
		if !leerJSON(w, r, &p) {
			return
		}
		if p.EfectivoContado == nil || *p.EfectivoContado < 0 || *p.EfectivoContado > 1e9 || math.IsNaN(*p.EfectivoContado) {
			responder(w, 400, map[string]string{"error": "efectivo_contado es obligatorio y no puede ser negativo"})
			return
		}
		t, err := svc.CerrarTurno(ses.Usuario.ID, *p.EfectivoContado)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, t)
	}))
	mux.HandleFunc("GET /v1/turnos", a.protegido(acceso.ReportesTurno, false, func(w http.ResponseWriter, r *http.Request, ses *acceso.Sesion) {
		q := r.URL.Query()
		lim, _ := strconv.Atoi(q.Get("limite"))
		ts, err := svc.Turnos(q.Get("operador"), lim)
		if err != nil {
			fallo(w, err)
			return
		}
		responder(w, 200, map[string]any{"turnos": ts})
	}))
	return mux
}

// celdaCSV neutraliza fórmulas: Excel y Calc ejecutan lo que empieza por = + - @ en una celda de texto.
func celdaCSV(t string) string {
	if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
		return "'" + t
	}
	return t
}

func escribirCSV(w http.ResponseWriter, rep *servicio.Reporte) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="ventas-%s-%s-a-%s.csv"`, rep.Agrupar, rep.Desde, rep.Hasta))
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte("\xef\xbb\xbf")) // BOM: Excel lee bien los acentos
	c := csv.NewWriter(w)
	c.Write([]string{rep.Agrupar, "ventas", "galones", "monto_rd"})
	fila := func(f servicio.FilaReporte) {
		c.Write([]string{celdaCSV(f.Nombre), strconv.Itoa(f.Ventas), strconv.FormatFloat(f.Volumen, 'f', 3, 64), strconv.FormatFloat(f.Monto, 'f', 2, 64)})
	}
	for _, f := range rep.Filas {
		fila(f)
	}
	fila(rep.Total)
	c.Flush()
}
