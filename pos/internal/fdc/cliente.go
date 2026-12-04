// Package fdc implementa el cliente IFSF FDC hacia el Fusion, con las particularidades
// observadas en el laboratorio (LogOn con InterfaceVersion, latido POS_Ready cada 10 s).
package fdc

import (
	"encoding/binary"
	"encoding/xml"
	"errors"
	"estacion/pos/internal/fcc"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrSinConexion = fcc.ErrSinConexion
	ErrTimeout     = fcc.ErrTimeout
)

// ErrFCC es un error de negocio devuelto por el Fusion (ErrorCode distinto de ERRCD_OK).
type ErrFCC = fcc.ErrFCC

// Respuesta de una petición.
type Respuesta struct {
	Resultado string // OverallResult
	Codigos   []string
	XML       string
}

// Evento no solicitado del Fusion.
type Evento struct {
	Tipo string // FPStateChange | FuelSaleTrx | FDC_Ready | ...
	XML  string
}

type VentaFCC = fcc.VentaFCC

type EstadoSurtidor = fcc.EstadoSurtidor

type Cliente struct {
	app, ws  string
	conn     net.Conn
	wmu      sync.Mutex
	pmu      sync.Mutex
	pend     map[string]chan *Respuesta
	n        atomic.Uint64
	Eventos  chan Evento
	cerrado  chan struct{}
	once     sync.Once
	Latido   time.Duration
	variante int // -1 = normal; >=0 = variante de latido en modo barrido (diagnóstico)
}

// Conectar abre la conexión, hace LogOn y arranca el latido.
func Conectar(addr, app, ws string) (*Cliente, error) {
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	cl := &Cliente{app: app, ws: ws, conn: c, pend: map[string]chan *Respuesta{}, Eventos: make(chan Evento, 256), cerrado: make(chan struct{}), Latido: 10 * time.Second, variante: -1}
	if strings.Contains(ModoLatido, "barrido") {
		cl.variante = int((conexiones.Add(1) - 1) % uint64(len(variantesLatido)))
		Registro.Info("fdc: variante de latido", "n", cl.variante, "descripcion", variantesLatido[cl.variante])
	}
	go cl.leer()
	r, err := cl.Peticion("LogOn", "<InterfaceVersion>1.0</InterfaceVersion>", 5*time.Second)
	if err != nil {
		cl.Cerrar()
		return nil, err
	}
	if r.Resultado != "Success" {
		cl.Cerrar()
		return nil, fmt.Errorf("fdc: LogOn rechazado: %s", r.Resultado)
	}
	go cl.latido()
	return cl, nil
}

func (c *Cliente) Cerrar() {
	c.once.Do(func() {
		close(c.cerrado)
		c.conn.Close()
	})
}

// Cerrado se cierra cuando la conexión se pierde.
func (c *Cliente) Cerrado() <-chan struct{} { return c.cerrado }

func (c *Cliente) enviar(x string) error {
	p := []byte(x)
	h := make([]byte, 6)
	binary.BigEndian.PutUint32(h[0:4], uint32(len(p)))
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.conn.Write(append(h, p...))
	return err
}

// pulso envía un POS_Ready (mensaje de vida del POS).
func (c *Cliente) pulso(eco string) error {
	if c.variante >= 0 {
		return c.pulsoVariante(eco)
	}
	id := strconv.FormatUint(c.n.Add(1), 10)
	switch {
	case eco != "" && strings.Contains(ModoLatido, "eco"):
		id = eco // mismo MessageID que el FDC_Ready al que se responde
	case strings.Contains(ModoLatido, "tiempo"):
		id = strconv.FormatInt(time.Now().Unix()-1767225600, 10) // segundos desde 2026-01-01: creciente entre conexiones
	}
	Registro.Debug("fdc: latido POS_Ready", "message_id", id, "modo", ModoLatido)
	if strings.Contains(ModoLatido, "sr") { // variante: el latido como ServiceRequest (el Fusion lo valida así)
		tipo := "POS_Ready"
		if strings.Contains(ModoLatido, "sr2") {
			tipo = "POSReady"
		}
		return c.enviar(fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" ?><ServiceRequest RequestType="%s" ApplicationSender="%s" WorkstationID="%s" RequestID="%s" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:noNamespaceSchemaLocation="FDC_%s_Request.xsd"><POSdata><POSTimeStamp>%s</POSTimeStamp></POSdata></ServiceRequest>`, tipo, c.app, c.ws, fmt.Sprintf("%08d", c.n.Add(1)), tipo, time.Now().Format("2006-01-02T15:04:05")))
	}
	x := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" ?><FDCMessage MessageType="POS_Ready" ApplicationSender="%s" WorkstationID="%s" MessageID="%s"><POSdata><POSTimeStamp>%s</POSTimeStamp></POSdata></FDCMessage>`, c.app, c.ws, id, time.Now().Format("2006-01-02T15:04:05"))
	return c.enviar(x)
}

// latido manda POS_Ready apenas hay sesión y luego cada Latido. El Fusion cierra la sesión
// a los ~30 s si no lo considera válido (visto en el laboratorio con el POS real).
func (c *Cliente) latido() {
	if err := c.pulso(""); err != nil {
		c.Cerrar()
		return
	}
	cada := c.Latido
	if strings.Contains(ModoLatido, "rapido") {
		cada = 3 * time.Second
	}
	t := time.NewTicker(cada)
	defer t.Stop()
	if strings.Contains(ModoLatido, "peticion") { // tráfico de peticiones: por si el Fusion mide inactividad de peticiones
		go func() {
			p := time.NewTicker(5 * time.Second)
			defer p.Stop()
			for {
				select {
				case <-c.cerrado:
					return
				case <-p.C:
					c.Peticion("GetFPState", `<DeviceClass Type="FP" DeviceID="*"/>`, 5*time.Second)
				}
			}
		}()
	}
	for {
		select {
		case <-c.cerrado:
			return
		case <-t.C:
			if err := c.pulso(""); err != nil {
				Registro.Warn("fdc: no se pudo enviar el latido", "err", err)
				c.Cerrar()
				return
			}
		}
	}
}

// Registro recibe los avisos de diagnóstico del cliente FDC (main lo reemplaza por el del POS).
var Registro = slog.Default()

var conexiones atomic.Uint64

// variantesLatido: formas de latido que prueba el modo "barrido", una por conexión (cada una dura
// ~30 s si el Fusion no la cuenta). La que mantenga la sesión viva es la correcta.
var variantesLatido = []string{
	0: "FDCMessage POS_Ready con xmlns:xsi/xsd y POSdata (espejo del FDC_Ready)",
	1: "FDCMessage POSReady con xmlns:xsi/xsd y POSdata",
	2: "FDCMessage POS_Ready con xmlns y FDCdata/FDCTimeStamp (idéntico al del Fusion)",
	3: "trama vacía (solo cabecera, largo 0)",
	4: "FDCMessage POSReady con xmlns y FDCdata/FDCTimeStamp",
	5: "eco: POS_Ready espejo solo como respuesta a cada FDC_Ready, con su MessageID",
	6: "FDCMessage POS_Ready espejo sin MessageID",
}

func (c *Cliente) pulsoVariante(eco string) error {
	const ns = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema"`
	ts := time.Now().Format("2006-01-02T15:04:05")
	id := strconv.FormatUint(c.n.Add(1), 10)
	mk := func(tipo, datos, hora, mid string) string {
		m := ""
		if mid != "" {
			m = ` MessageID="` + mid + `"`
		}
		return fmt.Sprintf("<?xml version=\"1.0\" encoding=\"UTF-8\" ?>\n<FDCMessage MessageType=\"%s\" ApplicationSender=\"%s\" WorkstationID=\"%s\"%s%s>\n    <%s>\n        <%s>%s</%s>\n    </%s>\n</FDCMessage>\n", tipo, c.app, c.ws, m, ns, datos, hora, ts, hora, datos)
	}
	Registro.Debug("fdc: latido de prueba", "variante", c.variante, "eco", eco)
	switch c.variante {
	case 0:
		return c.enviar(mk("POS_Ready", "POSdata", "POSTimeStamp", id))
	case 1:
		return c.enviar(mk("POSReady", "POSdata", "POSTimeStamp", id))
	case 2:
		return c.enviar(mk("POS_Ready", "FDCdata", "FDCTimeStamp", id))
	case 3:
		return c.enviar("")
	case 4:
		return c.enviar(mk("POSReady", "FDCdata", "FDCTimeStamp", id))
	case 5:
		if eco == "" {
			return nil
		}
		return c.enviar(mk("POS_Ready", "POSdata", "POSTimeStamp", eco))
	default:
		return c.enviar(mk("POS_Ready", "POSdata", "POSTimeStamp", ""))
	}
}

// ModoLatido (diagnóstico, flag -fdc-latido): "" = POS_Ready cada 10 s con contador propio;
// "eco" = además responde cada FDC_Ready con el mismo MessageID; "rapido" = POS_Ready cada 3 s; "peticion" = GetFPState cada 5 s; "barrido" = prueba una variante distinta en cada reconexión; "sr" = latido como ServiceRequest RequestType=POS_Ready; "sr2" = RequestType=POSReady; "tiempo" = MessageID creciente
// entre conexiones; "eco+tiempo" = ambos (eco manda).
var ModoLatido = ""

func recortar(s string) string {
	if len(s) > 1500 {
		return s[:1500] + "…"
	}
	return s
}

var reAttr = regexp.MustCompile(`(\w+)="([^"]*)"`)
var reErr = regexp.MustCompile(`<ErrorCode>([A-Z_0-9]+)</ErrorCode>`)

func (c *Cliente) leer() {
	defer c.Cerrar()
	var ultimo string // último mensaje recibido, para diagnosticar cierres
	for {
		h := make([]byte, 6)
		if _, err := io.ReadFull(c.conn, h); err != nil {
			select {
			case <-c.cerrado: // cierre propio: no es un aviso
			default:
				Registro.Warn("fdc: el Fusion cerró la sesión", "err", err, "ultimo_mensaje", recortar(ultimo))
			}
			return
		}
		n := binary.BigEndian.Uint32(h[0:4])
		if n > 4<<20 {
			return
		}
		if binary.BigEndian.Uint16(h[4:6]) == 1 { // hash MD5 de 16 bytes (no usado en el laboratorio)
			io.ReadFull(c.conn, make([]byte, 16))
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(c.conn, b); err != nil {
			return
		}
		s := string(b)
		ultimo = s
		Registro.Debug("fdc: recibido", "xml", recortar(s))
		i := strings.Index(s, "<ServiceResponse")
		j := strings.Index(s, "<FDCMessage")
		switch {
		case i >= 0 && (j < 0 || i < j):
			attrs := map[string]string{}
			fin := strings.Index(s[i:], ">")
			for _, m := range reAttr.FindAllStringSubmatch(s[i:i+fin], -1) {
				attrs[m[1]] = m[2]
			}
			r := &Respuesta{Resultado: attrs["OverallResult"], XML: s}
			for _, m := range reErr.FindAllStringSubmatch(s, -1) {
				r.Codigos = append(r.Codigos, m[1])
			}
			c.pmu.Lock()
			ch := c.pend[attrs["RequestID"]]
			delete(c.pend, attrs["RequestID"])
			c.pmu.Unlock()
			if ch != nil {
				ch <- r
			} else {
				Registro.Warn("fdc: respuesta sin petición pendiente", "resultado", r.Resultado, "xml", recortar(s))
			}
		case j >= 0:
			attrs := map[string]string{}
			fin := strings.Index(s[j:], ">")
			for _, m := range reAttr.FindAllStringSubmatch(s[j:j+fin], -1) {
				attrs[m[1]] = m[2]
			}
			if attrs["MessageType"] == "FDC_Ready" && (strings.Contains(ModoLatido, "eco") || c.variante == 5) {
				if err := c.pulso(attrs["MessageID"]); err != nil {
					return
				}
			}
			select {
			case c.Eventos <- Evento{Tipo: attrs["MessageType"], XML: s}:
			default: // buffer lleno: se descarta; la reconciliación recupera el estado
			}
		}
	}
}

// Peticion envía un ServiceRequest y espera su respuesta.
func (c *Cliente) Peticion(tipo, cuerpo string, espera time.Duration) (*Respuesta, error) {
	id := fmt.Sprintf("%08d", c.n.Add(1))
	ch := make(chan *Respuesta, 1)
	c.pmu.Lock()
	c.pend[id] = ch
	c.pmu.Unlock()
	x := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" ?><ServiceRequest RequestType="%s" ApplicationSender="%s" WorkstationID="%s" RequestID="%s" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:noNamespaceSchemaLocation="FDC_%s_Request.xsd"><POSdata><POSTimeStamp>%s</POSTimeStamp>%s</POSdata></ServiceRequest>`, tipo, c.app, c.ws, id, tipo, time.Now().Format("2006-01-02T15:04:05"), cuerpo)
	if err := c.enviar(x); err != nil {
		c.pmu.Lock()
		delete(c.pend, id)
		c.pmu.Unlock()
		return nil, ErrSinConexion
	}
	select {
	case r := <-ch:
		return r, nil
	case <-time.After(espera):
		c.pmu.Lock()
		delete(c.pend, id)
		c.pmu.Unlock()
		return nil, ErrTimeout
	case <-c.cerrado:
		return nil, ErrSinConexion
	}
}

func (c *Cliente) orden(tipo, cuerpo string) error { return c.ordenEspera(tipo, cuerpo, 5*time.Second) }

func (c *Cliente) ordenEspera(tipo, cuerpo string, espera time.Duration) error {
	r, err := c.Peticion(tipo, cuerpo, espera)
	if err != nil {
		return err
	}
	if r.Resultado != "Success" {
		return &ErrFCC{r.Resultado}
	}
	for _, k := range r.Codigos {
		if k != "ERRCD_OK" {
			return &ErrFCC{k}
		}
	}
	return nil
}

// Abrir pone en servicio un surtidor.
func (c *Cliente) Abrir(dev int) error {
	return c.orden("OpenDevice", fmt.Sprintf(`<DeviceClass Type="FP" DeviceID="%d"/>`, dev))
}

// Autorizar libera un surtidor para una venta con el token indicado.
func (c *Cliente) Autorizar(dev int, monto float64, token string, bloquear bool, productos []int) error {
	var pr strings.Builder
	if len(productos) > 0 {
		pr.WriteString("<ReleasedProducts>")
		for _, p := range productos {
			fmt.Fprintf(&pr, `<Product ProductNo="%d"/>`, p)
		}
		pr.WriteString("</ReleasedProducts>")
	}
	return c.orden("AuthoriseFuelPoint", fmt.Sprintf(`<DeviceClass Type="FP" DeviceID="%d"><MaxTrxAmount>%.2f</MaxTrxAmount><FuelMode ModeNo="1"/>%s<ReleaseToken>%s</ReleaseToken><LockFuelSaleTrx>%t</LockFuelSaleTrx></DeviceClass>`, dev, monto, pr.String(), token, bloquear))
}

func (c *Cliente) Bloquear(dev, seq int) error {
	return c.orden("LockFuelSaleTrx", fmt.Sprintf(`<DeviceClass Type="FP" DeviceID="%d" TransactionSeqNo="%d"/>`, dev, seq))
}

func (c *Cliente) Limpiar(dev, seq int) error {
	return c.orden("ClearFuelSaleTrx", fmt.Sprintf(`<DeviceClass Type="FP" DeviceID="%d" TransactionSeqNo="%d"/>`, dev, seq))
}

type Totalizador = fcc.Totalizador

type xmlTotales struct {
	Dev []struct {
		DeviceID string  `xml:"DeviceID,attr"`
		NozzleNo string  `xml:"NozzleNo,attr"`
		Amount   float64 `xml:"Amount"`
		Volume   float64 `xml:"Volume"`
	} `xml:"FDCdata>DeviceClass"`
}

// Totales lee los totalizadores de todas las mangueras.
func (c *Cliente) Totales() ([]Totalizador, error) {
	r, err := c.Peticion("GetTotals", `<DeviceClass Type="FP" DeviceID="*" NozzleNo="*"/>`, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if r.Resultado != "Success" {
		return nil, &ErrFCC{r.Resultado}
	}
	var t xmlTotales
	if err := xml.Unmarshal([]byte(strings.TrimPrefix(r.XML, `<?xml version="1.0" encoding="UTF-8" ?>`)), &t); err != nil {
		return nil, err
	}
	var out []Totalizador
	for _, d := range t.Dev {
		out = append(out, Totalizador{atoiS(d.DeviceID), atoiS(d.NozzleNo), d.Amount, d.Volume})
	}
	return out, nil
}

func atoiS(s string) int {
	n := 0
	fmt.Sscanf(s, "%d", &n)
	return n
}

type xmlTrx struct {
	D struct {
		DeviceID string  `xml:"DeviceID,attr"`
		NozzleNo string  `xml:"NozzleNo,attr"`
		Seq      string  `xml:"TransactionSeqNo,attr"`
		State    string  `xml:"State"`
		Token    string  `xml:"ReleaseToken"`
		Amount   float64 `xml:"Amount"`
		Volume   float64 `xml:"Volume"`
		Price    float64 `xml:"UnitPrice"`
		Product  string  `xml:"ProductNo1"`
		Lock     string  `xml:"LockingApplicationSender"`
	} `xml:"FDCdata>DeviceClass"`
}

// ParsearVenta interpreta un evento FuelSaleTrx.
func ParsearVenta(ev Evento) (VentaFCC, error) {
	var t xmlTrx
	if err := xml.Unmarshal([]byte(strings.TrimPrefix(ev.XML, `<?xml version="1.0" encoding="UTF-8" ?>`)), &t); err != nil {
		return VentaFCC{}, err
	}
	d := t.D
	return VentaFCC{atoiS(d.DeviceID), atoiS(d.NozzleNo), atoiS(d.Seq), d.State, d.Token, d.Amount, d.Volume, d.Price, atoiS(d.Product), d.Lock}, nil
}

type xmlFP struct {
	D struct {
		DeviceID string `xml:"DeviceID,attr"`
		State    string `xml:"DeviceState"`
		Lock     string `xml:"LockingApplicationSender"`
	} `xml:"FDCdata>DeviceClass"`
}

// ParsearEstado interpreta un evento FPStateChange.
func ParsearEstado(ev Evento) (EstadoSurtidor, error) {
	var t xmlFP
	if err := xml.Unmarshal([]byte(strings.TrimPrefix(ev.XML, `<?xml version="1.0" encoding="UTF-8" ?>`)), &t); err != nil {
		return EstadoSurtidor{}, err
	}
	return EstadoSurtidor{atoiS(t.D.DeviceID), t.D.State, t.D.Lock}, nil
}

type xmlDetalles struct {
	D []struct {
		DeviceID string  `xml:"DeviceID,attr"`
		NozzleNo string  `xml:"NozzleNo,attr"`
		Seq      string  `xml:"TransactionSeqNo,attr"`
		State    string  `xml:"State"`
		Token    string  `xml:"ReleaseToken"`
		Amount   float64 `xml:"Amount"`
		Volume   float64 `xml:"Volume"`
		Price    float64 `xml:"UnitPrice"`
		Product  string  `xml:"ProductNo1"`
		Lock     string  `xml:"LockingApplicationSender"`
	} `xml:"FDCdata>DeviceClass"`
}

// Detalles devuelve todas las transacciones pagables o bloqueadas del Fusion (con su ReleaseToken).
func (c *Cliente) Detalles() ([]VentaFCC, error) {
	r, err := c.Peticion("GetFuelSaleTrxDetails", `<DeviceClass Type="FP" DeviceID="*" TransactionSeqNo="*"/>`, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if r.Resultado != "Success" {
		return nil, &ErrFCC{r.Resultado}
	}
	var t xmlDetalles
	if err := xml.Unmarshal([]byte(r.XML), &t); err != nil {
		return nil, err
	}
	var out []VentaFCC
	for _, d := range t.D {
		if atoiS(d.Seq) == 0 { // ERRCD_NOTRANS
			continue
		}
		out = append(out, VentaFCC{atoiS(d.DeviceID), atoiS(d.NozzleNo), atoiS(d.Seq), d.State, d.Token, d.Amount, d.Volume, d.Price, atoiS(d.Product), d.Lock})
	}
	return out, nil
}

type xmlEstados struct {
	D []struct {
		DeviceID string `xml:"DeviceID,attr"`
		State    string `xml:"DeviceState"`
	} `xml:"FDCdata>DeviceClass"`
}

// Estados devuelve el estado de cada surtidor.
func (c *Cliente) Estados() (map[int]string, error) {
	r, err := c.Peticion("GetFPState", `<DeviceClass Type="FP" DeviceID="*"/>`, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if r.Resultado != "Success" {
		return nil, &ErrFCC{r.Resultado}
	}
	var t xmlEstados
	if err := xml.Unmarshal([]byte(r.XML), &t); err != nil {
		return nil, err
	}
	out := map[int]string{}
	for _, d := range t.D {
		out[atoiS(d.DeviceID)] = d.State
	}
	return out, nil
}

// CambiarPrecios envía ChangeFuelPrice con la forma del estándar IFSF Part 3-27 §14.12 SIN la etiqueta
// EffectiveDateTime:
//
//	<Product ProductNo="3"><FuelMode ModeNo="1"><PriceNew>1.039</PriceNew></FuelMode></Product>
//
// VERIFICADO en el Fusion de laboratorio (sonda v8, 3 dic 2026): con esa forma responde Success y cambia el precio en
// todos los DSP; con `<EffectiveDateTime></EffectiveDateTime>` vacío responde ValidationError. Sin fecha el cambio es
// inmediato. El Fusion tarda ~7 s en responder (actualiza los surtidores), por eso la espera es de 20 s, y después
// manda el no solicitado FuelPriceChange (el conector lo ignora). El POS guarda su propio calendario y nunca usa la
// programación del Fusion. Un producto por petición, en orden: si una falla, las anteriores ya quedaron aplicadas; el
// servicio lo detecta porque siempre lee los precios después (Precios) y reintenta la orden completa (idempotente).
// Modo de precio 1 (el único del laboratorio).
func (c *Cliente) CambiarPrecios(precios map[int]float64) error {
	prods := make([]int, 0, len(precios))
	for p := range precios {
		prods = append(prods, p)
	}
	sort.Ints(prods)
	for _, p := range prods {
		cuerpo := fmt.Sprintf(`<Product ProductNo="%d"><FuelMode ModeNo="1"><PriceNew>%s</PriceNew></FuelMode></Product>`,
			p, strconv.FormatFloat(precios[p], 'f', -1, 64))
		if err := c.ordenEspera("ChangeFuelPrice", cuerpo, 20*time.Second); err != nil {
			return err
		}
	}
	return nil
}

type xmlDSP struct {
	DSP []struct {
		ID string `xml:"DeviceID,attr"`
		P  []struct {
			ProductNo string `xml:"ProductNo,attr"`
			Nombre    string `xml:"ProductName,attr"`
			Precios   []struct {
				Modo string `xml:"ModeNo,attr"`
				V    string `xml:",chardata"`
			} `xml:"FuelPrice"`
		} `xml:"Product"`
	} `xml:"FDCdata>DeviceClass"`
}

func (c *Cliente) leerDSP() (*xmlDSP, error) {
	r, err := c.Peticion("GetDSPConfiguration", ``, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if r.Resultado != "Success" {
		return nil, &ErrFCC{r.Resultado}
	}
	var t xmlDSP
	if err := xml.Unmarshal([]byte(strings.TrimPrefix(r.XML, `<?xml version="1.0" encoding="UTF-8" ?>`)), &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// Nombres devuelve el nombre de cada producto como lo da el Fusion (atributo ProductName de
// GetDSPConfiguration). Los productos sin nombre no aparecen.
func (c *Cliente) Nombres() (map[int]string, error) {
	t, err := c.leerDSP()
	if err != nil {
		return nil, err
	}
	out := map[int]string{}
	for _, d := range t.DSP {
		for _, p := range d.P {
			if n := strings.TrimSpace(p.Nombre); n != "" {
				out[atoiS(p.ProductNo)] = n
			}
		}
	}
	return out, nil
}

// ErrPreciosDistintos: el mismo producto tiene precios diferentes entre surtidores; no se puede dar un precio único.
var ErrPreciosDistintos = errors.New("el Fusion tiene precios distintos para el mismo producto")

// Precios lee el precio vigente por producto con GetDSPConfiguration (VERIFICADO en el Fusion real, 3 dic 2026:
// GetFuelPrices no existe y responde FormatError). El precio vive en cada DSP (surtidor) y por modo de precio;
// se usa el modo 1 (el único del laboratorio). Si un producto difiere entre surtidores devuelve ErrPreciosDistintos.
func (c *Cliente) Precios() (map[int]float64, error) {
	t, err := c.leerDSP()
	if err != nil {
		return nil, err
	}
	out := map[int]float64{}
	for _, d := range t.DSP {
		for _, p := range d.P {
			for _, pr := range p.Precios {
				if strings.TrimSpace(pr.Modo) != "1" {
					continue
				}
				v, err := strconv.ParseFloat(strings.TrimSpace(pr.V), 64)
				if err != nil {
					return nil, fmt.Errorf("precio ilegible %q: %w", pr.V, err)
				}
				prod := atoiS(p.ProductNo)
				if ant, ok := out[prod]; ok && math.Abs(ant-v) > 1e-9 {
					return nil, fmt.Errorf("%w: producto %d", ErrPreciosDistintos, prod)
				}
				out[prod] = v
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("GetDSPConfiguration sin precios")
	}
	return out, nil
}
