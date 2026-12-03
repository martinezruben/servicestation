// Simulador de Fusion (IFSF FDC) basado en el laboratorio Fusion 5.9.9.
// Imita sus particularidades: LogOn exige InterfaceVersion, latido POS_Ready/FDC_Ready cada 10 s,
// "POSReady" se rechaza, NoLogon sin sesión, cierre a los 30 s sin latido.
package main

import (
	"encoding/binary"
	"encoding/xml"
	"flag"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type deviceClass struct {
	Type             string `xml:"Type,attr"`
	DeviceID         string `xml:"DeviceID,attr"`
	NozzleNo         string `xml:"NozzleNo,attr"`
	TransactionSeqNo string `xml:"TransactionSeqNo,attr"`
	MaxTrxAmount     string `xml:"MaxTrxAmount"`
	MaxTrxVolume     string `xml:"MaxTrxVolume"`
	ReleaseToken     string `xml:"ReleaseToken"`
	LockFuelSaleTrx  string `xml:"LockFuelSaleTrx"`
	Products         []struct {
		No string `xml:"ProductNo,attr"`
	} `xml:"ReleasedProducts>Product"`
}

type mensaje struct {
	XMLName     xml.Name
	RequestType string `xml:"RequestType,attr"`
	MessageType string `xml:"MessageType,attr"`
	App         string `xml:"ApplicationSender,attr"`
	WS          string `xml:"WorkstationID,attr"`
	RequestID   string `xml:"RequestID,attr"`
	POS         struct {
		InterfaceVersion string      `xml:"InterfaceVersion"`
		Device           deviceClass `xml:"DeviceClass"`
		// ChangeFuelPrice según IFSF Part 3-27 §14.12: Product/FuelMode/{PriceNew,EffectiveDateTime}.
		// La forma EXACTA que acepta el Fusion de Wayne aún se debe confirmar en el laboratorio.
		Prices []struct {
			ProductNo string `xml:"ProductNo,attr"`
			Modes     []struct {
				ModeNo   string  `xml:"ModeNo,attr"`
				PriceNew string  `xml:"PriceNew"`
				Efectiva *string `xml:"EffectiveDateTime"` // nil = ausente
			} `xml:"FuelMode"`
		} `xml:"Product"`
	} `xml:"POSdata"`
}

type venta struct {
	Seq      int
	Pump     int
	Nozzle   int
	Producto int
	Monto    float64
	Volumen  float64
	Precio   float64
	Estado   string // Payable | Locked
	Token    string
	LockedBy string
	AuthBy   string
}

type surtidor struct {
	Estado  string
	Locked  string
	Totales [3]struct{ Monto, Vol float64 }
}

type sesion struct {
	c      net.Conn
	app    string
	ws     string
	logged bool
	mu     sync.Mutex
	ultimo time.Time
}

type fcc struct {
	mu         sync.Mutex
	surt       [4]*surtidor
	ventas     []*venta
	seq        int
	sesiones   map[*sesion]bool
	precios    map[int]float64 // precio vigente por producto
	tInicio    time.Duration
	tDespacho  time.Duration
	prodNozzle [3]int
}

var productosConocidos = []int{3, 6, 7, 8, 9}

func nuevo(estado string, precio float64, tIni, tDes time.Duration) *fcc {
	pr := map[int]float64{}
	for _, p := range productosConocidos {
		pr[p] = precio
	}
	f := &fcc{sesiones: map[*sesion]bool{}, precios: pr, tInicio: tIni, tDespacho: tDes, seq: 120300, prodNozzle: [3]int{3, 6, 8}}
	for i := range f.surt {
		f.surt[i] = &surtidor{Estado: estado}
	}
	return f
}

func ts() string { return time.Now().Format("2006-01-02T15:04:05") }

func (s *sesion) enviar(xmlStr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := []byte(`<?xml version="1.0" encoding="UTF-8" ?>` + "\n" + xmlStr)
	h := make([]byte, 6)
	binary.BigEndian.PutUint32(h[0:4], uint32(len(p)))
	s.c.Write(append(h, p...))
}

func resp(m *mensaje, resultado, cuerpo string) string {
	if cuerpo == "" {
		return fmt.Sprintf(`<ServiceResponse RequestType="%s" ApplicationSender="%s" WorkstationID="%s" RequestID="%s" OverallResult="%s" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema" />`, m.RequestType, m.App, m.WS, m.RequestID, resultado)
	}
	return fmt.Sprintf(`<ServiceResponse RequestType="%s" ApplicationSender="%s" WorkstationID="%s" RequestID="%s" OverallResult="%s" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema">
    <FDCdata>
        <FDCTimeStamp>%s</FDCTimeStamp>
%s    </FDCdata>
</ServiceResponse>`, m.RequestType, m.App, m.WS, m.RequestID, resultado, ts(), cuerpo)
}

func ok(m *mensaje, dev string) string {
	return resp(m, "Success", dev+"        <ErrorCode>ERRCD_OK</ErrorCode>\n")
}

func (f *fcc) difundir(x string) {
	f.mu.Lock()
	var ss []*sesion
	for s := range f.sesiones {
		if s.logged {
			ss = append(ss, s)
		}
	}
	f.mu.Unlock()
	for _, s := range ss {
		s.enviar(x)
	}
}

var msgSeq atomic.Int64

func sigMsgID() int { return int(msgSeq.Add(1)) }

func (f *fcc) fpStateChange(i int) string {
	s := f.surt[i-1]
	id := sigMsgID()
	var nz strings.Builder
	for n := 1; n <= 3; n++ {
		up := "NozzleDown"
		if (s.Estado == "FDC_STARTED" || s.Estado == "FDC_FUELLING") && n == 1 {
			up = "NozzleUp"
		}
		fmt.Fprintf(&nz, `            <Nozzle NozzleNo="%d"><LogicalNozzle>%s</LogicalNozzle><LogicalState>Unlocked</LogicalState><TankLogicalState>Unlocked</TankLogicalState><ErrorCode>ERRCD_OK</ErrorCode></Nozzle>`+"\n", n, up)
	}
	return fmt.Sprintf(`<FDCMessage MessageType="FPStateChange" ApplicationSender="FDC" WorkstationID="FDC01" MessageID="%d" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
    <FDCdata>
        <FDCTimeStamp>%s</FDCTimeStamp>
        <DeviceClass Type="FP" DeviceID="%d" PumpNo="%d">
            <DeviceState>%s</DeviceState>
            <LockingApplicationSender>%s</LockingApplicationSender>
%s        </DeviceClass>
    </FDCdata>
</FDCMessage>`, id, ts(), i, i, s.Estado, s.Locked, nz.String())
}

func (f *fcc) fuelSaleTrx(v *venta) string {
	id := sigMsgID()
	return fmt.Sprintf(`<FDCMessage MessageType="FuelSaleTrx" ApplicationSender="FDC" WorkstationID="FDC01" MessageID="%d" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
    <FDCdata>
        <FDCTimeStamp>%s</FDCTimeStamp>
        <DeviceClass Type="FP" DeviceID="%d" PumpNo="%d" NozzleNo="%d" TransactionSeqNo="%d">
            <State>%s</State>
            <ReleaseToken>%s</ReleaseToken>
            <FuelMode ModeNo="1"></FuelMode>
            <Amount>%.2f</Amount>
            <Volume>%.3f</Volume>
            <UnitPrice>%.3f</UnitPrice>
            <ProductNo1>%d</ProductNo1>
            <LockingApplicationSender>%s</LockingApplicationSender>
            <AuthorisationApplicationSender>%s</AuthorisationApplicationSender>
            <ErrorCode>ERRCD_OK</ErrorCode>
        </DeviceClass>
    </FDCdata>
</FDCMessage>`, id, ts(), v.Pump, v.Pump, v.Nozzle, v.Seq, v.Estado, v.Token, v.Monto, v.Volumen, v.Precio, v.Producto, v.LockedBy, v.AuthBy)
}

func atoi(s string) int {
	n := 0
	fmt.Sscanf(s, "%d", &n)
	return n
}

func (f *fcc) despachar(i int, nozzle int, v *venta, lock string) {
	time.Sleep(f.tInicio)
	f.mu.Lock()
	f.surt[i-1].Estado = "FDC_STARTED"
	x := f.fpStateChange(i)
	f.mu.Unlock()
	f.difundir(x)
	time.Sleep(f.tInicio)
	f.mu.Lock()
	f.surt[i-1].Estado = "FDC_FUELLING"
	x = f.fpStateChange(i)
	f.mu.Unlock()
	f.difundir(x)
	time.Sleep(f.tDespacho)
	f.mu.Lock()
	s := f.surt[i-1]
	s.Totales[nozzle-1].Monto += v.Monto
	s.Totales[nozzle-1].Vol += v.Volumen
	if lock == "true" && f.conectadoLocked(v.AuthBy) {
		v.Estado = "Locked"
		v.LockedBy = v.AuthBy
		s.Locked = v.AuthBy
	} else {
		v.Estado = "Payable"
	}
	f.ventas = append(f.ventas, v)
	s.Estado = "FDC_READY"
	x1 := f.fuelSaleTrx(v)
	x2 := f.fpStateChange(i)
	f.mu.Unlock()
	f.difundir(x1)
	f.difundir(x2)
}

// conectadoLocked: el llamador ya tiene f.mu. Un POS desconectado no puede ser dueño de un bloqueo.
func (f *fcc) conectadoLocked(app string) bool {
	for s := range f.sesiones {
		if s.logged && s.app == app {
			return true
		}
	}
	return false
}

func (f *fcc) manejar(s *sesion, m *mensaje) {
	if m.XMLName.Local == "FDCMessage" {
		if m.MessageType == "POS_Ready" {
			return
		}
		s.enviar(`<ServiceResponse RequestType="` + m.MessageType + `" ApplicationSender="" WorkstationID="" RequestID="" OverallResult="MissingMandatoryData" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema" />`)
		s.c.Close()
		return
	}
	switch m.RequestType {
	case "LogOn":
		if m.POS.InterfaceVersion == "" {
			s.enviar(resp(m, "ValidationError", ""))
			return
		}
		f.mu.Lock()
		s.logged, s.app, s.ws = true, m.App, m.WS
		f.mu.Unlock()
		s.enviar(resp(m, "Success", "        <InterfaceVersion>1.0</InterfaceVersion>\n        <ErrorCode>ERRCD_OK</ErrorCode>\n"))
		return
	case "LogOff":
		s.enviar(ok(m, ""))
		f.mu.Lock()
		s.logged = false
		f.mu.Unlock()
		return
	}
	if !s.logged {
		s.enviar(resp(m, "NoLogon", ""))
		return
	}
	d := m.POS.Device
	switch m.RequestType {
	case "VersionInfo":
		s.enviar(resp(m, "Success", "        <InterfaceVersion>1.0</InterfaceVersion>\n        <FDCsupplier>SIMULADOR (Fusion)</FDCsupplier>\n        <FDCrelease>5.9.9</FDCrelease>\n        <FDCversion>2.2.2</FDCversion>\n        <ErrorCode>ERRCD_OK</ErrorCode>\n"))
	case "GetCountrySettings":
		s.enviar(resp(m, "Success", "        <VolumeUnit>Gallons</VolumeUnit>\n        <CurrencyCode>USD</CurrencyCode>\n        <LevelUnit>inch</LevelUnit>\n        <TemperatureUnit>Far</TemperatureUnit>\n        <CountryCode>0001</CountryCode>\n        <ErrorCode>ERRCD_OK</ErrorCode>\n"))
	case "GetProductTable":
		s.enviar(resp(m, "Success", "        <FuelProducts>\n            <Product ProductNo=\"3\" ProductName=\"Gasolina Excellium\" />\n            <Product ProductNo=\"6\" ProductName=\"Gasolina Regular\" />\n            <Product ProductNo=\"7\" ProductName=\"Diesel Regular\" />\n            <Product ProductNo=\"8\" ProductName=\"Diesel Excellium\" />\n            <Product ProductNo=\"9\" ProductName=\"Gasolina Racing X\" />\n        </FuelProducts>\n        <ErrorCode>ERRCD_OK</ErrorCode>\n"))
	case "GetFuelPrices":
		// Verificado en el Fusion real (sonda, 3 dic 2026): este mensaje NO existe, responde FormatError sin cuerpo.
		s.enviar(resp(m, "FormatError", ""))
	case "GetDSPConfiguration":
		// Formato copiado de la respuesta real del Fusion (sonda): un DSP por surtidor con sus productos y precios
		// por modo, y dentro el FP con sus mangueras. Los precios son los de f.precios.
		nombres := map[int]string{3: "Gasolina Excellium", 6: "Gasolina Regular", 8: "Diesel Excellium"}
		var b strings.Builder
		f.mu.Lock()
		for i := range f.surt {
			fmt.Fprintf(&b, "        <DeviceClass Type=\"DSP\" DeviceID=\"%d\">\n", i+1)
			for _, p := range f.prodNozzle {
				fmt.Fprintf(&b, "            <Product ProductNo=\"%d\" ProductName=\"%s\" ProductColour=\"FF0000\">\n                <FuelPrice ModeNo=\"1\">%g</FuelPrice>\n            </Product>\n", p, nombres[p], f.precios[p])
			}
			fmt.Fprintf(&b, "            <DeviceClass Type=\"FP\" DeviceID=\"%d\" PumpNo=\"%d\">\n", i+1, i+1)
			for n, p := range f.prodNozzle {
				fmt.Fprintf(&b, "                <Nozzle NozzleNo=\"%d\">\n                    <ProductID ProductNo=\"%d\" TankNo1=\"0\" />\n                </Nozzle>\n", n+1, p)
			}
			b.WriteString("                <ErrorCode>ERRCD_OK</ErrorCode>\n            </DeviceClass>\n            <ErrorCode>ERRCD_OK</ErrorCode>\n        </DeviceClass>\n")
		}
		f.mu.Unlock()
		s.enviar(resp(m, "Success", b.String()))
	case "ChangeFuelPrice": // IFSF §14.12. Todo o nada dentro de una misma petición. Aplica de inmediato.
		// Comportamiento del Fusion real (sonda v8): la etiqueta EffectiveDateTime VACÍA es ValidationError (sin cuerpo);
		// ausente es válida. Una fecha se acepta pero se ignora.
		for _, p := range m.POS.Prices {
			for _, md := range p.Modes {
				if md.Efectiva != nil && strings.TrimSpace(*md.Efectiva) == "" {
					s.enviar(resp(m, "ValidationError", ""))
					return
				}
			}
		}
		nuevos := map[int]float64{}
		codigo := "ERRCD_OK"
		n := 0
		for _, p := range m.POS.Prices {
			prod := atoi(p.ProductNo)
			f.mu.Lock()
			_, existe := f.precios[prod]
			f.mu.Unlock()
			if !existe {
				codigo = "ERRCD_BADPROD"
			}
			for _, md := range p.Modes {
				n++
				var v float64
				fmt.Sscanf(md.PriceNew, "%f", &v)
				if md.ModeNo != "1" || v <= 0 {
					codigo = "ERRCD_BADVAL"
				}
				nuevos[prod] = v
			}
		}
		if n == 0 {
			codigo = "ERRCD_BADVAL"
		}
		if codigo == "ERRCD_OK" {
			var avisos []string
			f.mu.Lock()
			for k, v := range nuevos {
				antes := f.precios[k]
				f.precios[k] = v
				avisos = append(avisos, fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" ?>`+"\n"+`<FDCMessage MessageType="FuelPriceChange" ApplicationSender="%s" WorkstationID="%s" MessageID="%d"><FDCdata><FDCTimeStamp>%s</FDCTimeStamp><Product ProductNo="%d"><FuelMode ModeNo="1"><NewPrice>%g</NewPrice><OldPrice>%g</OldPrice><EffectiveDateTime>%s</EffectiveDateTime></FuelMode></Product><ErrorCode>ERRCD_OK</ErrorCode></FDCdata></FDCMessage>`, m.App, m.WS, sigMsgID(), ts(), k, v, antes, ts()))
			}
			f.mu.Unlock()
			defer func() {
				for _, a := range avisos { // el Fusion real avisa después de responder
					s.enviar(a)
				}
			}()
		}
		s.enviar(resp(m, "Success", "        <ErrorCode>"+codigo+"</ErrorCode>\n"))
	case "GetModeTable":
		s.enviar(resp(m, "Success", "        <FuelMode ModeNo=\"1\" ModeName=\"fuelm01\" />\n        <ErrorCode>ERRCD_OK</ErrorCode>\n"))
	case "GetTLGConfiguration":
		s.enviar(resp(m, "WrongConfiguration", ""))
	case "GetFPState":
		var b strings.Builder
		f.mu.Lock()
		for i, sp := range f.surt {
			fmt.Fprintf(&b, "        <DeviceClass Type=\"FP\" DeviceID=\"%d\">\n            <DeviceState>%s</DeviceState>\n            <LockingApplicationSender>%s</LockingApplicationSender>\n            <ErrorCode>ERRCD_OK</ErrorCode>\n        </DeviceClass>\n", i+1, sp.Estado, sp.Locked)
		}
		f.mu.Unlock()
		s.enviar(resp(m, "Success", b.String()))
	case "GetTotals":
		var b strings.Builder
		f.mu.Lock()
		for i, sp := range f.surt {
			for n := 0; n < 3; n++ {
				fmt.Fprintf(&b, "        <DeviceClass Type=\"FP\" DeviceID=\"%d\" PumpNo=\"%d\" NozzleNo=\"%d\">\n            <Amount>%.2f</Amount>\n            <Volume>%.3f</Volume>\n            <ProductNo1>%d</ProductNo1>\n            <ErrorCode>ERRCD_OK</ErrorCode>\n        </DeviceClass>\n", i+1, i+1, n+1, sp.Totales[n].Monto, sp.Totales[n].Vol, f.prodNozzle[n])
			}
		}
		f.mu.Unlock()
		s.enviar(resp(m, "Success", b.String()))
	case "GetAvailableFuelSaleTrxs":
		var b strings.Builder
		f.mu.Lock()
		for _, v := range f.ventas {
			fmt.Fprintf(&b, "        <DeviceClass Type=\"FP\" DeviceID=\"%d\" PumpNo=\"%d\" TransactionSeqNo=\"%d\">\n            <State>%s</State>\n            <ReleaseToken>%s</ReleaseToken>\n            <ErrorCode>ERRCD_OK</ErrorCode>\n        </DeviceClass>\n", v.Pump, v.Pump, v.Seq, v.Estado, v.Token)
		}
		f.mu.Unlock()
		if b.Len() == 0 {
			b.WriteString("        <DeviceClass Type=\"FP\" DeviceID=\"1\" PumpNo=\"1\">\n            <ErrorCode>ERRCD_NOTRANS</ErrorCode>\n        </DeviceClass>\n")
		}
		s.enviar(resp(m, "Success", b.String()))
	case "GetFuelSaleTrxDetails", "GetFuelSalesTrxDetails":
		var b strings.Builder
		f.mu.Lock()
		for _, v := range f.ventas {
			if d.DeviceID != "*" && d.DeviceID != "" && atoi(d.DeviceID) != v.Pump {
				continue
			}
			fmt.Fprintf(&b, "        <DeviceClass Type=\"FP\" DeviceID=\"%d\" PumpNo=\"%d\" NozzleNo=\"%d\" TransactionSeqNo=\"%d\">\n            <State>%s</State>\n            <ReleaseToken>%s</ReleaseToken>\n            <Amount>%.2f</Amount>\n            <Volume>%.3f</Volume>\n            <UnitPrice>%.3f</UnitPrice>\n            <ProductNo1>%d</ProductNo1>\n            <LockingApplicationSender>%s</LockingApplicationSender>\n            <ErrorCode>ERRCD_OK</ErrorCode>\n        </DeviceClass>\n", v.Pump, v.Pump, v.Nozzle, v.Seq, v.Estado, v.Token, v.Monto, v.Volumen, v.Precio, v.Producto, v.LockedBy)
		}
		f.mu.Unlock()
		if b.Len() == 0 {
			b.WriteString("        <DeviceClass Type=\"FP\" DeviceID=\"1\" PumpNo=\"1\">\n            <ErrorCode>ERRCD_NOTRANS</ErrorCode>\n        </DeviceClass>\n")
		}
		s.enviar(resp(m, "Success", b.String()))
	case "OpenDevice":
		i := atoi(d.DeviceID)
		if i < 1 || i > 4 {
			s.enviar(resp(m, "Success", fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%s\"><ErrorCode>ERRCD_BADDEV</ErrorCode></DeviceClass>\n", d.DeviceID)))
			return
		}
		f.mu.Lock()
		if f.surt[i-1].Estado == "FDC_CLOSED" {
			f.surt[i-1].Estado = "FDC_READY"
		}
		x := f.fpStateChange(i)
		f.mu.Unlock()
		s.enviar(ok(m, fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%d\">\n            ", i)+"</DeviceClass>\n"))
		f.difundir(x)
	case "AuthoriseFuelPoint":
		i := atoi(d.DeviceID)
		f.mu.Lock()
		if i < 1 || i > 4 {
			f.mu.Unlock()
			s.enviar(resp(m, "Success", "        <DeviceClass Type=\"FP\" DeviceID=\""+d.DeviceID+"\"><ErrorCode>ERRCD_BADDEV</ErrorCode></DeviceClass>\n"))
			return
		}
		sp := f.surt[i-1]
		if sp.Estado != "FDC_READY" {
			f.mu.Unlock()
			s.enviar(resp(m, "Success", fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%d\"><ErrorCode>ERRCD_DEVLOCK</ErrorCode></DeviceClass>\n", i)))
			return
		}
		sin := 0
		for _, v := range f.ventas {
			if v.Pump == i {
				sin++
			}
		}
		if sin >= 10 {
			f.mu.Unlock()
			s.enviar(resp(m, "Success", fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%d\"><ErrorCode>ERRCD_MAXSTACKLIMIT</ErrorCode></DeviceClass>\n", i)))
			return
		}
		// manguera: primera cuyo producto esté liberado
		nozzle, prod := 1, f.prodNozzle[0]
		if len(d.Products) > 0 {
			nozzle = 0
			for n, p := range f.prodNozzle {
				for _, rp := range d.Products {
					if atoi(rp.No) == p && nozzle == 0 {
						nozzle, prod = n+1, p
					}
				}
			}
			if nozzle == 0 {
				f.mu.Unlock()
				s.enviar(resp(m, "Success", fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%d\"><ErrorCode>ERRCD_BADPROD</ErrorCode></DeviceClass>\n", i)))
				return
			}
		}
		var monto, vol float64
		fmt.Sscanf(d.MaxTrxAmount, "%f", &monto)
		fmt.Sscanf(d.MaxTrxVolume, "%f", &vol)
		pp := f.precios[prod]
		if monto == 0 && vol > 0 {
			monto = vol * pp
		}
		if monto == 0 {
			monto = 20
		}
		vol = monto / pp
		f.seq++
		v := &venta{Seq: f.seq, Pump: i, Nozzle: nozzle, Producto: prod, Monto: monto, Volumen: vol, Precio: pp, Token: d.ReleaseToken, AuthBy: m.App}
		sp.Estado = "FDC_AUTHORISED"
		x := f.fpStateChange(i)
		f.mu.Unlock()
		s.enviar(ok(m, fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%d\">\n            ", i)+"</DeviceClass>\n"))
		f.difundir(x)
		go f.despachar(i, nozzle, v, d.LockFuelSaleTrx)
	case "LockFuelSaleTrx", "UnlockFuelSaleTrx", "ClearFuelSaleTrx":
		seq := atoi(d.TransactionSeqNo)
		f.mu.Lock()
		var v *venta
		idx := -1
		for k, x := range f.ventas {
			if x.Seq == seq {
				v, idx = x, k
			}
		}
		if v == nil {
			f.mu.Unlock()
			s.enviar(resp(m, "Success", fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%s\" TransactionSeqNo=\"%d\"><ErrorCode>ERRCD_NOTRANS</ErrorCode></DeviceClass>\n", d.DeviceID, seq)))
			return
		}
		if v.Estado == "Locked" && v.LockedBy != m.App && m.RequestType != "UnlockFuelSaleTrx" {
			f.mu.Unlock()
			s.enviar(resp(m, "Success", fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%d\" TransactionSeqNo=\"%d\"><ErrorCode>ERRCD_TRANSLOCKED</ErrorCode></DeviceClass>\n", v.Pump, seq)))
			return
		}
		switch m.RequestType {
		case "LockFuelSaleTrx":
			v.Estado, v.LockedBy = "Locked", m.App
		case "UnlockFuelSaleTrx":
			v.Estado, v.LockedBy = "Payable", ""
		case "ClearFuelSaleTrx":
			v.Estado = "Cleared"
			f.ventas = append(f.ventas[:idx], f.ventas[idx+1:]...)
		}
		x := f.fuelSaleTrx(v)
		f.mu.Unlock()
		s.enviar(ok(m, fmt.Sprintf("        <DeviceClass Type=\"FP\" DeviceID=\"%d\" TransactionSeqNo=\"%d\">\n            ", v.Pump, seq)+"</DeviceClass>\n"))
		f.difundir(x)
	default:
		s.enviar(resp(m, "UnknownRequest", ""))
	}
}

func (f *fcc) servir(c net.Conn) {
	s := &sesion{c: c, ultimo: time.Now()}
	f.mu.Lock()
	f.sesiones[s] = true
	f.mu.Unlock()
	defer func() {
		c.Close()
		f.mu.Lock()
		delete(f.sesiones, s)
		var xs []string
		for _, v := range f.ventas { // al caer el POS que bloqueó, se desbloquea
			if v.Estado == "Locked" && v.LockedBy == s.app && s.app != "" {
				v.Estado, v.LockedBy = "Payable", ""
				f.surt[v.Pump-1].Locked = ""
				xs = append(xs, f.fuelSaleTrx(v))
			}
		}
		f.mu.Unlock()
		for _, x := range xs {
			f.difundir(x)
		}
	}()
	stop := make(chan struct{})
	defer close(stop)
	go func() { // FDC_Ready y vigilancia del latido
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				f.mu.Lock()
				logged, app, ws, ultimo := s.logged, s.app, s.ws, s.ultimo
				f.mu.Unlock()
				if logged && time.Since(ultimo) > 30*time.Second {
					c.Close()
					return
				}
				if logged {
					s.enviar(fmt.Sprintf(`<FDCMessage MessageType="FDC_Ready" ApplicationSender="%s" WorkstationID="%s" MessageID="%d" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><FDCdata><FDCTimeStamp>%s</FDCTimeStamp></FDCdata></FDCMessage>`, app, ws, sigMsgID(), ts()))
				}
			}
		}
	}()
	for {
		h := make([]byte, 6)
		if _, err := io.ReadFull(c, h); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(h[0:4])
		if n > 1<<20 {
			return
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		var m mensaje
		if err := xml.Unmarshal(body, &m); err != nil {
			s.enviar(`<ServiceResponse RequestType="" ApplicationSender="" WorkstationID="" RequestID="" OverallResult="ValidationError" />`)
			continue
		}
		f.mu.Lock()
		s.ultimo = time.Now()
		f.mu.Unlock()
		f.manejar(s, &m)
	}
}

func main() {
	addr := flag.String("escuchar", ":4710", "dirección de escucha")
	estado := flag.String("estado", "FDC_READY", "estado inicial de los surtidores (FDC_READY, FDC_CLOSED, FDC_ERRORSTATE)")
	precio := flag.Float64("precio", 5.0, "precio por galón")
	flag.Parse()
	f := nuevo(*estado, *precio, time.Second, 2*time.Second)
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("Simulador FCC escuchando en", *addr)
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go f.servir(c)
	}
}
