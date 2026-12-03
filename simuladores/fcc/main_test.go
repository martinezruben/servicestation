package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"testing"
	"time"
)

type cli struct {
	t *testing.T
	c net.Conn
}

func conectar(t *testing.T, f *fcc) *cli {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		b, err := l.Accept()
		if err == nil {
			f.servir(b)
		}
		l.Close()
	}()
	a, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return &cli{t, a}
}

func (c *cli) enviar(x string) {
	p := []byte(x)
	h := make([]byte, 6)
	binary.BigEndian.PutUint32(h, uint32(len(p)))
	c.c.Write(append(h, p...))
}

func (c *cli) leer() string {
	c.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	h := make([]byte, 6)
	if _, err := io.ReadFull(c.c, h); err != nil {
		c.t.Fatalf("lectura: %v", err)
	}
	b := make([]byte, binary.BigEndian.Uint32(h))
	io.ReadFull(c.c, b)
	return string(b)
}

// lee hasta encontrar un mensaje que contenga sub
func (c *cli) hasta(sub string) string {
	for i := 0; i < 20; i++ {
		m := c.leer()
		if strings.Contains(m, sub) {
			return m
		}
	}
	c.t.Fatalf("no llegó %q", sub)
	return ""
}

func req(tipo, app, id, cuerpo string) string {
	return fmt.Sprintf(`<ServiceRequest RequestType="%s" ApplicationSender="%s" WorkstationID="W" RequestID="%s"><POSdata><POSTimeStamp>2026-01-01T00:00:00</POSTimeStamp>%s</POSdata></ServiceRequest>`, tipo, app, id, cuerpo)
}

func logon(c *cli, app string) {
	c.enviar(req("LogOn", app, "1", "<InterfaceVersion>1.0</InterfaceVersion>"))
	if r := c.leer(); !strings.Contains(r, `OverallResult="Success"`) {
		c.t.Fatalf("logon: %s", r)
	}
}

func TestLogOnValidaciones(t *testing.T) {
	f := nuevo("FDC_READY", 5, 10*time.Millisecond, 10*time.Millisecond)
	c := conectar(t, f)
	c.enviar(req("GetTotals", "POS1", "1", ""))
	if r := c.leer(); !strings.Contains(r, "NoLogon") {
		t.Fatalf("esperaba NoLogon: %s", r)
	}
	c.enviar(req("LogOn", "POS1", "2", ""))
	if r := c.leer(); !strings.Contains(r, "ValidationError") {
		t.Fatalf("esperaba ValidationError: %s", r)
	}
	logon(c, "POS1")
	// POSReady (nombre del estándar) debe ser rechazado y cerrar
	c.enviar(`<FDCMessage MessageType="POSReady" ApplicationSender="POS1" WorkstationID="W" MessageID="1"/>`)
	if r := c.leer(); !strings.Contains(r, "MissingMandatoryData") {
		t.Fatalf("esperaba MissingMandatoryData: %s", r)
	}
}

func TestVentaCompletaConToken(t *testing.T) {
	f := nuevo("FDC_READY", 5, 10*time.Millisecond, 10*time.Millisecond)
	c := conectar(t, f)
	logon(c, "POS1")
	c.enviar(req("AuthoriseFuelPoint", "POS1", "2", `<DeviceClass Type="FP" DeviceID="2"><MaxTrxAmount>50.00</MaxTrxAmount><ReleaseToken>VENTA-0001</ReleaseToken><LockFuelSaleTrx>true</LockFuelSaleTrx></DeviceClass>`))
	if r := c.hasta("AuthoriseFuelPoint"); !strings.Contains(r, "ERRCD_OK") {
		t.Fatalf("autorizar: %s", r)
	}
	trx := c.hasta(`MessageType="FuelSaleTrx"`)
	for _, s := range []string{"<State>Locked</State>", "<ReleaseToken>VENTA-0001</ReleaseToken>", "<Amount>50.00</Amount>", "<Volume>10.000</Volume>"} {
		if !strings.Contains(trx, s) {
			t.Fatalf("falta %s en %s", s, trx)
		}
	}
	// Otro cliente no puede limpiar una venta bloqueada por POS1
	c2 := conectar(t, f)
	logon(c2, "FLOTA1")
	seq := trx[strings.Index(trx, `TransactionSeqNo="`)+18:]
	seq = seq[:strings.Index(seq, `"`)]
	c2.enviar(req("ClearFuelSaleTrx", "FLOTA1", "3", `<DeviceClass Type="FP" DeviceID="2" TransactionSeqNo="`+seq+`"/>`))
	if r := c2.leer(); !strings.Contains(r, "ERRCD_TRANSLOCKED") {
		t.Fatalf("esperaba TRANSLOCKED: %s", r)
	}
	// El dueño limpia
	c.enviar(req("ClearFuelSaleTrx", "POS1", "4", `<DeviceClass Type="FP" DeviceID="2" TransactionSeqNo="`+seq+`"/>`))
	c.hasta("ClearFuelSaleTrx")
	// totales actualizados
	c.enviar(req("GetTotals", "POS1", "5", ""))
	if r := c.hasta("GetTotals"); !strings.Contains(r, "<Amount>50.00</Amount>") {
		t.Fatalf("totales: %s", r)
	}
}

func TestDesbloqueoAlCaerPOS(t *testing.T) {
	f := nuevo("FDC_READY", 5, 10*time.Millisecond, 10*time.Millisecond)
	c := conectar(t, f)
	logon(c, "POS1")
	c2 := conectar(t, f)
	logon(c2, "POS2")
	c.enviar(req("AuthoriseFuelPoint", "POS1", "2", `<DeviceClass Type="FP" DeviceID="1"><MaxTrxAmount>10</MaxTrxAmount><ReleaseToken>T1</ReleaseToken><LockFuelSaleTrx>true</LockFuelSaleTrx></DeviceClass>`))
	c.hasta(`<State>Locked</State>`)
	c.c.Close() // cae POS1
	if r := c2.hasta(`<State>Payable</State>`); !strings.Contains(r, "T1") {
		t.Fatalf("esperaba venta liberada con token: %s", r)
	}
}

func TestSurtidorOcupadoYLimite(t *testing.T) {
	f := nuevo("FDC_ERRORSTATE", 5, 10*time.Millisecond, 10*time.Millisecond)
	c := conectar(t, f)
	logon(c, "POS1")
	c.enviar(req("AuthoriseFuelPoint", "POS1", "2", `<DeviceClass Type="FP" DeviceID="1"><MaxTrxAmount>10</MaxTrxAmount><ReleaseToken>T</ReleaseToken></DeviceClass>`))
	if r := c.leer(); !strings.Contains(r, "ERRCD_DEVLOCK") {
		t.Fatalf("esperaba DEVLOCK: %s", r)
	}
}

// Regresión: difundir lee el estado de las sesiones mientras otras hacen LogOn/LogOff.
// Antes de proteger logged/app con el candado, -race lo detectaba de forma intermitente.
func TestLogOnConcurrenteConDifusion(t *testing.T) {
	f := nuevo("FDC_READY", 5, 10*time.Millisecond, 10*time.Millisecond)
	fin := make(chan struct{})
	hecho := make(chan struct{})
	go func() {
		defer close(hecho)
		for {
			select {
			case <-fin:
				return
			default:
				f.difundir("<x/>")
				time.Sleep(time.Millisecond)
			}
		}
	}()
	for i := 0; i < 20; i++ {
		c := conectar(t, f)
		c.enviar(req("LogOn", fmt.Sprintf("POS%d", i), "1", "<InterfaceVersion>1.0</InterfaceVersion>"))
		c.hasta(`OverallResult="Success"`) // la difusión puede llegar antes que la respuesta
		c.c.Close()
	}
	close(fin)
	<-hecho
}

func precioDe(t *testing.T, c *cli, prod int) string {
	t.Helper()
	c.enviar(req("GetDSPConfiguration", "POS1", "p", ""))
	r := c.hasta("GetDSPConfiguration")
	m := regexp.MustCompile(fmt.Sprintf(`ProductNo="%d"[^>]*>\s*<FuelPrice ModeNo="1">([^<]+)</FuelPrice>`, prod)).FindStringSubmatch(r)
	if m == nil {
		t.Fatalf("producto %d no está: %s", prod, r)
	}
	return m[1]
}

func TestGetFuelPricesNoExisteComoEnElFusionReal(t *testing.T) {
	f := nuevo("FDC_READY", 5, 10*time.Millisecond, 10*time.Millisecond)
	c := conectar(t, f)
	logon(c, "POS1")
	c.enviar(req("GetFuelPrices", "POS1", "p", ""))
	if r := c.hasta("GetFuelPrices"); !strings.Contains(r, `OverallResult="FormatError"`) {
		t.Fatalf("esperaba FormatError: %s", r)
	}
}

func TestCambioDePrecioTodoONada(t *testing.T) {
	f := nuevo("FDC_READY", 5, 10*time.Millisecond, 10*time.Millisecond)
	c := conectar(t, f)
	logon(c, "POS1")
	if got := precioDe(t, c, 3); got != "5" {
		t.Fatalf("precio inicial %s", got)
	}
	c.enviar(req("ChangeFuelPrice", "POS1", "2", `<Product ProductNo="3"><FuelMode ModeNo="1"><PriceNew>295.5</PriceNew></FuelMode></Product><Product ProductNo="6"><FuelMode ModeNo="1"><PriceNew>280.25</PriceNew></FuelMode></Product>`))
	if r := c.hasta("ChangeFuelPrice"); !strings.Contains(r, "ERRCD_OK") {
		t.Fatalf("cambiar: %s", r)
	}
	if precioDe(t, c, 3) != "295.5" || precioDe(t, c, 6) != "280.25" || precioDe(t, c, 8) != "5" {
		t.Fatal("precios mal aplicados")
	}
	// un producto desconocido o un valor inválido rechaza TODO: no se aplica la parte buena
	for _, malo := range []string{
		`<Product ProductNo="3"><FuelMode ModeNo="1"><PriceNew>1.000</PriceNew></FuelMode></Product><Product ProductNo="99"><FuelMode ModeNo="1"><PriceNew>2.000</PriceNew></FuelMode></Product>`,
		`<Product ProductNo="3"><FuelMode ModeNo="1"><PriceNew>1.000</PriceNew></FuelMode></Product><Product ProductNo="6"><FuelMode ModeNo="1"><PriceNew>0</PriceNew></FuelMode></Product>`,
		``,
	} {
		c.enviar(req("ChangeFuelPrice", "POS1", "3", malo))
		if r := c.hasta("ChangeFuelPrice"); strings.Contains(r, "ERRCD_OK") {
			t.Fatalf("debía rechazar %q: %s", malo, r)
		}
		if precioDe(t, c, 3) != "295.5" {
			t.Fatalf("se aplicó parte de un cambio rechazado (%q)", malo)
		}
	}
}

func TestLaVentaUsaElPrecioVigenteDelProducto(t *testing.T) {
	f := nuevo("FDC_READY", 5, 10*time.Millisecond, 10*time.Millisecond)
	c := conectar(t, f)
	logon(c, "POS1")
	c.enviar(req("ChangeFuelPrice", "POS1", "2", `<Product ProductNo="3"><FuelMode ModeNo="1"><PriceNew>10.000</PriceNew></FuelMode></Product>`))
	c.hasta("ChangeFuelPrice")
	c.enviar(req("AuthoriseFuelPoint", "POS1", "3", `<DeviceClass Type="FP" DeviceID="1"><MaxTrxAmount>50.00</MaxTrxAmount><ReleaseToken>V1</ReleaseToken></DeviceClass>`))
	c.hasta("AuthoriseFuelPoint")
	trx := c.hasta(`MessageType="FuelSaleTrx"`)
	for _, s := range []string{"<Volume>5.000</Volume>", "<UnitPrice>10.000</UnitPrice>"} {
		if !strings.Contains(trx, s) {
			t.Fatalf("falta %s en %s", s, trx)
		}
	}
}

func TestEffectiveDateTimeVacioEsValidationError(t *testing.T) {
	f := nuevo("FDC_READY", 5, 10*time.Millisecond, 10*time.Millisecond)
	c := conectar(t, f)
	logon(c, "POS1")
	c.enviar(req("ChangeFuelPrice", "POS1", "9", `<Product ProductNo="3"><FuelMode ModeNo="1"><PriceNew>7</PriceNew><EffectiveDateTime></EffectiveDateTime></FuelMode></Product>`))
	if r := c.hasta("ChangeFuelPrice"); !strings.Contains(r, `OverallResult="ValidationError"`) {
		t.Fatalf("esperaba ValidationError: %s", r)
	}
	if precioDe(t, c, 3) != "5" {
		t.Fatal("el precio no debía cambiar")
	}
	// ausente: válido, y el Fusion avisa con FuelPriceChange
	c.enviar(req("ChangeFuelPrice", "POS1", "10", `<Product ProductNo="3"><FuelMode ModeNo="1"><PriceNew>7</PriceNew></FuelMode></Product>`))
	if r := c.hasta("ChangeFuelPrice"); !strings.Contains(r, "ERRCD_OK") {
		t.Fatalf("cambiar: %s", r)
	}
	if r := c.hasta("FuelPriceChange"); !strings.Contains(r, "<OldPrice>5</OldPrice>") || !strings.Contains(r, "<NewPrice>7</NewPrice>") {
		t.Fatalf("aviso: %s", r)
	}
}
