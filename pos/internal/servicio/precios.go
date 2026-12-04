package servicio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"estacion/pos/internal/almacen"
	"estacion/pos/internal/fcc"
)

// Flujo de precios (ver docs/SINCRONIZACION_PRECIOS.md): una orden (del host o local) llega al POS,
// el POS decide cuándo ejecutarla, la manda al Fusion y confirma leyendo los precios. La lista de
// precios del POS cambia solo cuando el Fusion confirma.

var (
	ErrOrden          = errors.New("orden de precio no válida")
	ErrOrdenEstado    = errors.New("la orden ya no se puede cancelar")
	ErrNombreProducto = errors.New("el nombre del producto debe tener de 2 a 40 caracteres")
)

// OrdenEvento es el cuerpo de `precios.orden`.
type OrdenEvento struct {
	ID        string     `json:"id"`
	Estado    string     `json:"estado"`
	Motivo    string     `json:"motivo,omitempty"`
	AplicarEn *time.Time `json:"aplicar_en,omitempty"`
}

// PedidoOrden es lo que el host (o un usuario) manda.
type PedidoOrden struct {
	ID        string
	Items     []almacen.ItemPrecio
	AplicarEn *time.Time // nil = inmediato
	Origen    string     // host | local
	Por       string
}

const maxOrdenItems = 50

// RecibirOrden valida y guarda la orden. Repetir el id devuelve la original (existia=true).
func (s *Servicio) RecibirOrden(p PedidoOrden) (o *almacen.OrdenPrecio, existia bool, err error) {
	if p.ID == "" && p.Origen == "local" { // las locales nacen en la estación: el POS les pone id
		p.ID = "local-" + nuevoID()
	}
	if p.ID == "" || len(p.ID) > 64 {
		return nil, false, fmt.Errorf("%w: falta id (máximo 64 caracteres)", ErrOrden)
	}
	if len(p.Items) == 0 || len(p.Items) > maxOrdenItems {
		return nil, false, fmt.Errorf("%w: debe traer de 1 a %d productos", ErrOrden, maxOrdenItems)
	}
	vistos := map[int]bool{}
	for _, it := range p.Items {
		switch {
		case it.Producto <= 0:
			return nil, false, fmt.Errorf("%w: producto %d", ErrOrden, it.Producto)
		case vistos[it.Producto]:
			return nil, false, fmt.Errorf("%w: producto %d repetido", ErrOrden, it.Producto)
		case it.Precio <= 0 || it.Precio > 100000 || math.IsNaN(it.Precio):
			return nil, false, fmt.Errorf("%w: precio del producto %d", ErrOrden, it.Producto)
		case len(it.Nombre) > 60:
			return nil, false, fmt.Errorf("%w: nombre demasiado largo", ErrOrden)
		}
		vistos[it.Producto] = true
	}
	if p.AplicarEn != nil && p.AplicarEn.After(time.Now().Add(366*24*time.Hour)) {
		return nil, false, fmt.Errorf("%w: aplicar_en a más de un año", ErrOrden)
	}
	if p.Origen == "" {
		p.Origen = "host"
	}
	return s.alm.CrearOrden(&almacen.OrdenPrecio{ID: p.ID, Origen: p.Origen, Por: p.Por, AplicarEn: p.AplicarEn, Items: p.Items})
}

func (s *Servicio) Orden(id string) (*almacen.OrdenPrecio, error) { return s.alm.Orden(id) }

func (s *Servicio) Ordenes(estado string, limite int) ([]*almacen.OrdenPrecio, error) {
	return s.alm.Ordenes(estado, limite)
}

// CancelarOrden cancela una orden que aún no empezó a enviarse al Fusion. Idempotente.
func (s *Servicio) CancelarOrden(id string) (*almacen.OrdenPrecio, error) {
	o, err := s.alm.Orden(id)
	if err != nil {
		return nil, err
	}
	if o.Estado == almacen.OrdCancelada {
		return o, nil
	}
	err = s.alm.ActualizarOrden(id, []string{almacen.OrdRecibida, almacen.OrdProgramada}, almacen.OrdCancelada, map[string]any{"motivo": "cancelada"})
	if errors.Is(err, almacen.ErrTransicionOrden) {
		return nil, ErrOrdenEstado
	}
	if err != nil {
		return nil, err
	}
	return s.alm.Orden(id)
}

// planificarPrecios corre mientras viva ctx: cada tick aplica lo que ya toca, en orden.
func (s *Servicio) planificarPrecios(ctx context.Context) {
	t := time.NewTicker(s.cfg.PlanificadorCada)
	defer t.Stop()
	for {
		s.procesarOrdenes(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// procesarOrdenes recorre las órdenes pendientes en el orden de su hora. Una orden pendiente de
// reintento detiene a las siguientes: dos cambios del mismo producto nunca se cruzan.
func (s *Servicio) procesarOrdenes(ahora time.Time) {
	ords, err := s.alm.OrdenesPendientes()
	if err != nil {
		s.log.Warn("precios: no se pudieron leer las órdenes", "err", err)
		return
	}
	for _, o := range ords {
		if o.AplicarEn != nil && o.AplicarEn.After(ahora) { // todavía no es la hora
			if o.Estado == almacen.OrdRecibida {
				s.alm.ActualizarOrden(o.ID, []string{almacen.OrdRecibida}, almacen.OrdProgramada, nil)
			}
			break // las siguientes son aún más tarde
		}
		if o.Proximo.After(ahora) {
			break
		}
		if !s.aplicarOrden(o, ahora) {
			break
		}
	}
}

// aplicarOrden devuelve true si la orden terminó (APLICADA o FALLIDA) y false si debe reintentarse.
func (s *Servicio) aplicarOrden(o *almacen.OrdenPrecio, ahora time.Time) bool {
	c, err := s.cliente()
	if err != nil { // sin Fusion no es un intento: se espera a que conecte
		const espera = "esperando conexión con el Fusion"
		if o.Motivo != espera {
			s.alm.ActualizarOrden(o.ID, []string{o.Estado}, o.Estado, map[string]any{"motivo": espera})
		}
		return false
	}
	nuevos := make(map[int]float64, len(o.Items))
	for _, it := range o.Items {
		nuevos[it.Producto] = it.Precio
	}
	campos := map[string]any{"intentos": o.Intentos + 1, "motivo": "", "proximo": ""}
	if o.Enviada == nil {
		campos["enviada"] = fmtTs(ahora)
	}
	if err := s.alm.ActualizarOrden(o.ID, []string{almacen.OrdRecibida, almacen.OrdProgramada, almacen.OrdEnviando}, almacen.OrdEnviando, campos); err != nil {
		return false // la cancelaron justo ahora, o ya no existe
	}
	intento := o.Intentos + 1

	antes, err := c.Precios()
	if err != nil {
		return s.falloOrden(o, intento, err, "no se pudieron leer los precios del Fusion")
	}
	if b, err := json.Marshal(antes); err == nil && o.Antes == nil {
		s.alm.ActualizarOrden(o.ID, []string{almacen.OrdEnviando}, almacen.OrdEnviando, map[string]any{"antes": string(b)})
	}
	if n := s.alm.VentasActivas(); n > 0 {
		s.log.Warn("precios: hay ventas en curso mientras cambia el precio (pregunta 24 a Wayne)", "orden", o.ID, "ventas_activas", n)
	}
	if err := c.CambiarPrecios(nuevos); err != nil {
		return s.falloOrden(o, intento, err, "el Fusion rechazó el cambio")
	}
	despues, err := c.Precios()
	if err != nil {
		return s.falloOrden(o, intento, err, "no se pudo confirmar leyendo los precios")
	}
	for p, v := range nuevos {
		if math.Abs(despues[p]-v) > 0.0005 {
			return s.falloOrden(o, intento, nil, fmt.Sprintf("el Fusion no confirmó: producto %d quedó en %.3f, se pidió %.3f", p, despues[p], v))
		}
	}
	// el Fusion confirmó: recién ahora cambia la lista de precios del POS
	prev, _ := s.alm.Precios()
	nombres := map[int]string{}
	for _, p := range prev {
		nombres[p.Producto] = p.Nombre
	}
	for _, it := range o.Items {
		nombre := it.Nombre
		if nombre == "" {
			nombre = nombres[it.Producto]
		}
		if nombre == "" {
			nombre = fmt.Sprintf("Producto %d", it.Producto)
		}
		if err := s.alm.FijarPrecio(it.Producto, nombre, it.Precio, o.Por); err != nil {
			s.log.Error("precios: el Fusion cambió pero no se pudo guardar la lista", "orden", o.ID, "err", err)
		}
	}
	db, _ := json.Marshal(despues)
	fin := map[string]any{"despues": string(db), "aplicada": fmtTs(ahora), "motivo": ""}
	if o.AplicarEn != nil {
		if d := ahora.Sub(*o.AplicarEn); d > 2*s.cfg.PlanificadorCada {
			fin["atraso_seg"] = int(d.Seconds())
		}
	}
	if err := s.alm.ActualizarOrden(o.ID, []string{almacen.OrdEnviando}, almacen.OrdAplicada, fin); err != nil {
		s.log.Error("precios: no se pudo marcar aplicada", "orden", o.ID, "err", err)
	}
	if lista, err := s.alm.Precios(); err == nil {
		s.bus.Publicar("precios.actualizados", "", lista)
	}
	s.log.Info("precios: orden aplicada", "orden", o.ID, "productos", len(o.Items))
	return true
}

// falloOrden decide entre reintentar con espera creciente y dar la orden por FALLIDA.
func (s *Servicio) falloOrden(o *almacen.OrdenPrecio, intento int, err error, contexto string) bool {
	motivo := contexto
	if err != nil {
		motivo += ": " + err.Error()
	}
	permanente := errors.Is(err, fcc.ErrNoImplementado)
	var ef *fcc.ErrFCC
	if errors.As(err, &ef) && (ef.Codigo == "ERRCD_BADPROD" || ef.Codigo == "ERRCD_BADVAL") {
		permanente = true
	}
	if permanente || intento >= s.cfg.MaxIntentosPrecio {
		s.log.Error("precios: orden fallida", "orden", o.ID, "intentos", intento, "motivo", motivo)
		s.alm.ActualizarOrden(o.ID, []string{almacen.OrdEnviando}, almacen.OrdFallida, map[string]any{"motivo": motivo})
		return true
	}
	espera := s.cfg.EsperaPrecio << (intento - 1)
	if espera > 5*time.Minute || espera <= 0 {
		espera = 5 * time.Minute
	}
	s.log.Warn("precios: se reintentará", "orden", o.ID, "intento", intento, "en", espera, "motivo", motivo)
	s.alm.ActualizarOrden(o.ID, []string{almacen.OrdEnviando}, almacen.OrdEnviando, map[string]any{"motivo": motivo, "proximo": fmtTs(time.Now().Add(espera))})
	return false
}

func fmtTs(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// leerPreciosFusion trae del Fusion el producto y el precio vigentes y actualiza la lista del POS (panel y app).
// Se ejecuta al conectar y cada minuto: el Fusion manda; el POS solo conserva el NOMBRE que se le puso al producto
// (el nombre sale del Fusion si el conector lo da; si no, entra como "Producto N" hasta que se nombre). Si el Fusion no responde,
// la lista queda como estaba y se avisa en el registro.
func (s *Servicio) leerPreciosFusion(c fcc.Conector) {
	leidos, err := c.Precios()
	if err != nil {
		s.log.Warn("precios: no se pudieron leer del Fusion", "err", err)
		return
	}
	prev, _ := s.alm.Precios()
	actual := map[int]almacen.Precio{}
	for _, p := range prev {
		actual[p.Producto] = p
	}
	// Nombres del Fusion (si el conector los da). Solo reemplazan el nombre por defecto "Producto N":
	// uno puesto a mano en el POS no se pisa.
	var nombres map[int]string
	if nc, ok := c.(interface {
		Nombres() (map[int]string, error)
	}); ok {
		if n, err := nc.Nombres(); err == nil {
			nombres = n
		}
	}
	cambio := false
	for prod, precio := range leidos {
		p, existe := actual[prod]
		nombre := p.Nombre
		if nombre == "" || nombre == fmt.Sprintf("Producto %d", prod) {
			if n := nombres[prod]; n != "" {
				nombre = n
			}
		}
		if nombre == "" {
			nombre = fmt.Sprintf("Producto %d", prod)
		}
		if existe && math.Abs(p.Precio-precio) < 0.0005 && nombre == p.Nombre {
			continue
		}
		if err := s.alm.FijarPrecio(prod, nombre, precio, "fusion"); err != nil {
			s.log.Error("precios: no se pudo guardar el precio leído del Fusion", "producto", prod, "err", err)
			continue
		}
		cambio = true
	}
	if cambio {
		if lista, err := s.alm.Precios(); err == nil {
			s.bus.Publicar("precios.actualizados", "", lista)
		}
	}
}

// NombrarProducto cambia solo el nombre que el POS muestra para un producto del Fusion (no toca el precio del Fusion).
func (s *Servicio) NombrarProducto(producto int, nombre string) error {
	nombre = strings.TrimSpace(nombre)
	if n := len([]rune(nombre)); n < 2 || n > 40 {
		return ErrNombreProducto
	}
	prev, err := s.alm.Precios()
	if err != nil {
		return err
	}
	for _, p := range prev {
		if p.Producto == producto {
			if err := s.alm.FijarPrecio(producto, nombre, p.Precio, p.Por); err != nil {
				return err
			}
			if lista, err := s.alm.Precios(); err == nil {
				s.bus.Publicar("precios.actualizados", "", lista)
			}
			return nil
		}
	}
	return almacen.ErrNoExiste // el producto aparece cuando el POS lo lee del Fusion
}
