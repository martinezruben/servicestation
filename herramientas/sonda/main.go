// Sonda de exploración del Fusion (modo solo lectura por defecto).
// Uso:
//
//	sonda -host 192.168.1.20 -modo puertos
//	sonda -host 192.168.1.20 -modo router            (estado, config, totales)
//	sonda -host 192.168.1.20 -modo router -escuchar 60
//	sonda -host 192.168.1.20 -modo fdc -app POS1 -ws POS01
//	sonda -host 192.168.1.20 -modo fdc -escribir-precio 3=1.5 -restaurar 3=999.9   (SOLO laboratorio)
//
// Sin -escribir-precio no escribe nada. No autoriza surtidores ni limpia ventas. Guarda todo en sonda.log.
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

var logf *os.File
var respuestas = make(chan string, 64)
var version = "sonda v9"

func log(format string, a ...any) {
	line := fmt.Sprintf("%s ", time.Now().Format("15:04:05.000")) + fmt.Sprintf(format, a...)
	fmt.Println(line)
	if logf != nil {
		fmt.Fprintln(logf, line)
	}
}

// --- Message Router (puerto 3011): len|crypt|2|user|tipo|evento|dest|orig|params|^ ---
func routerMsg(evento string, params ...string) []byte {
	cuerpo := "5|2||POST|" + evento + "|||" + strings.Join(params, "|") + "|^"
	// len cuenta desde <message version> hasta ^ inclusive (no incluye "5|"); ejemplo del manual: 00035|5|2||POST|REQ_PUMP_STATUS_ID_003||||^
	return []byte(fmt.Sprintf("%05d|%s", len(cuerpo)-2, cuerpo))
}

func router(host string, puerto, escuchar int, abrir bool) {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, puerto), 5*time.Second)
	if err != nil {
		log("ROUTER no conecta: %v", err)
		return
	}
	defer c.Close()
	log("ROUTER conectado a %s:%d", host, puerto)
	go func() {
		r := bufio.NewReader(c)
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				log("<< %s", strings.ReplaceAll(string(buf[:n]), "^", "^\n   "))
			}
			if err != nil {
				log("ROUTER cerrado: %v", err)
				return
			}
		}
	}()
	consultas := [][]string{
		{"REQ_GET_FUSION_VERSION"},
		{"REQ_FCRT_GET_GRAL_CONFIG"},
		{"REQ_FCRT_PUMPS_CONFIG", "PC=sonda", "MID=1"},
		{"REQ_FCRT_GRADES_CONFIG"},
		{"REQ_FCRT_TANK_CONFIG"},
		{"REQ_PUMP_STATUS_ID_000"},
		{"REQ_PUMP_GET_INFO_ID_001"},
		{"REQ_PUMP_GET_TOTALS_ID_001"},
		{"REQ_PAYMENT_GET_BUFFER_STATUS", "PM=0"},
		{"REQ_LAST_CONFIG_ID", "CT=DC"},
	}
	for _, q := range consultas {
		m := routerMsg(q[0], q[1:]...)
		log(">> %s", string(m))
		c.Write(m)
		time.Sleep(700 * time.Millisecond)
	}
	if abrir {
		// SOLO LABORATORIO: abre (pone en servicio) todos los surtidores
		m := routerMsg("REQ_PUMP_OPEN_ID_000")
		log(">> %s", string(m))
		c.Write(m)
		time.Sleep(2 * time.Second)
		m = routerMsg("REQ_PUMP_STATUS_ID_000")
		log(">> %s", string(m))
		c.Write(m)
		time.Sleep(2 * time.Second)
	}
	if escuchar > 0 {
		// suscribirse a todo y mantener vivo con ECHO cada 100 s
		sub := "5|2||SUBSCRIBE|ALL||||^"
		c.Write([]byte(fmt.Sprintf("%05d|%s", len(sub)-2, sub)))
		log("Escuchando eventos %d s (suscripción ALL)...", escuchar)
		fin := time.Now().Add(time.Duration(escuchar) * time.Second)
		for time.Now().Before(fin) {
			time.Sleep(time.Second)
		}
	} else {
		time.Sleep(2 * time.Second)
	}
}

// --- IFSF FDC (XML): marco = longitud 32 bits + id algoritmo 16 bits + hash + XML ---
func fdcEnviar(c net.Conn, xml string) {
	payload := []byte(xml)
	hdr := make([]byte, 6)
	binary.BigEndian.PutUint32(hdr[0:4], uint32(len(payload)))
	binary.BigEndian.PutUint16(hdr[4:6], 0) // 0 = sin autenticación (probar primero así)
	c.Write(append(hdr, payload...))
}

func fdcSolicitud(tipo, app, ws, id, cuerpo string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" ?>
<ServiceRequest RequestType="%s" ApplicationSender="%s" WorkstationID="%s" RequestID="%s"><POSdata><POSTimeStamp>%s</POSTimeStamp>%s</POSdata></ServiceRequest>`,
		tipo, app, ws, id, time.Now().Format("2006-01-02T15:04:05"), cuerpo)
}

func fdcLogOn(app, ws, id, ver string, xsd bool) string {
	attrs := ""
	if xsd {
		attrs = ` xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:noNamespaceSchemaLocation="FDC_LogOn_Request.xsd"`
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" ?>
<ServiceRequest RequestType="LogOn" ApplicationSender="%s" WorkstationID="%s" RequestID="%s"%s><POSdata><POSTimeStamp>%s</POSTimeStamp><InterfaceVersion>%s</InterfaceVersion></POSdata></ServiceRequest>`,
		app, ws, id, attrs, time.Now().Format("2006-01-02T15:04:05"), ver)
}

// esperarRespuesta espera la respuesta con ese RequestID (descarta las demás: FDC_Ready, FuelPriceChange...).
// El Fusion tarda ~7 s en contestar ChangeFuelPrice, por eso la espera es larga.
func esperarRespuesta(id string, espera time.Duration) string {
	fin := time.After(espera)
	for {
		select {
		case r := <-respuestas:
			if strings.Contains(r, `RequestID="`+id+`"`) {
				return r
			}
		case <-fin:
			return ""
		}
	}
}

// precioActual extrae el precio de un producto (modo 1) de una respuesta GetDSPConfiguration; "" si no está.
func precioActual(r, prod string) string {
	i := strings.Index(r, `<Product ProductNo="`+prod+`"`)
	if i < 0 {
		return ""
	}
	r = r[i:]
	j := strings.Index(r, `<FuelPrice ModeNo="1">`)
	if j < 0 {
		return ""
	}
	r = r[j+len(`<FuelPrice ModeNo="1">`):]
	return r[:strings.Index(r, "<")]
}

// pruebaPrecio prueba formas de ChangeFuelPrice del estándar IFSF (Part 3-27 §14.12). Resultado de la sonda v9 en el
// laboratorio: SIN etiqueta EffectiveDateTime responde Success y cambia el precio (tarda ~7 s); con la etiqueta vacía
// responde ValidationError. Los precios se leen con GetDSPConfiguration. Siempre intenta dejar el precio original.
// "escribir"/"restaurar": "prod=precio". No se llama sin -escribir-precio.
func pruebaPrecio(c net.Conn, app, ws, escribir, restaurar string) {
	kv := strings.SplitN(strings.TrimSpace(escribir), "=", 2)
	if len(kv) != 2 {
		log("-escribir-precio debe ser prod=precio")
		return
	}
	prod, nuevo := kv[0], kv[1]
	rest := strings.SplitN(strings.TrimSpace(restaurar), "=", 2)
	if len(rest) != 2 || rest[0] != prod {
		log("ABORTO: falta -restaurar %s=<precio actual>; no se escribe sin poder restaurar", prod)
		return
	}
	n := 0
	enviar := func(tipo, cuerpo string, espera time.Duration) string {
		n++
		id := fmt.Sprintf("P%04d", n)
		log(">> %s %s (ESCRITURA DE LABORATORIO)", tipo, id)
		fdcEnviar(c, fdcSolicitud(tipo, app, ws, id, cuerpo))
		r := esperarRespuesta(id, espera)
		if r == "" {
			log("   sin respuesta a %s en %v", id, espera)
		}
		return r
	}
	leer := func() string { return precioActual(enviar("GetDSPConfiguration", "", 5*time.Second), prod) }
	cambiar := func(precio, efectiva string) string {
		return enviar("ChangeFuelPrice", fmt.Sprintf(`<Product ProductNo="%s"><FuelMode ModeNo="1"><PriceNew>%s</PriceNew>%s</FuelMode></Product>`, prod, precio, efectiva), 20*time.Second)
	}
	original := leer()
	log("precio original del producto %s: %q", prod, original)
	if original == "" {
		log("ABORTO: no se pudo leer el precio original")
		return
	}
	formas := []struct{ nombre, efectiva string }{
		{"IFSF sin EffectiveDateTime", ``},
		{"IFSF con EffectiveDateTime ahora", `<EffectiveDateTime>` + time.Now().Format("2006-01-02T15:04:05") + `</EffectiveDateTime>`},
	}
	for _, f := range formas {
		log("--- forma: %s ---", f.nombre)
		r := cambiar(nuevo, f.efectiva)
		log("   respuesta: %s", strings.Join(strings.Fields(r), " "))
		actual := leer()
		log("   precio leído tras el cambio: %q", actual)
		if actual == nuevo && nuevo != original {
			log("RESULTADO: la forma %q CAMBIÓ el precio del producto %s de %s a %s", f.nombre, prod, original, nuevo)
		}
		if actual != original && actual != "" {
			// restaurar al valor pedido en -restaurar (normalmente igual al original)
			cambiar(rest[1], f.efectiva)
			log("   precio tras restaurar: %q (pedido: %s)", leer(), rest[1])
			return
		}
	}
	log("RESULTADO: ninguna forma cambió el precio")
}

func fdc(host string, puerto int, app, ws string, escuchar int, ifver, escribir, restaurar string) {
	c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, puerto), 5*time.Second)
	if err != nil {
		log("FDC no conecta: %v", err)
		return
	}
	defer c.Close()
	log("FDC conectado a %s:%d", host, puerto)
	go func() {
		for {
			hdr := make([]byte, 6)
			if _, err := io.ReadFull(c, hdr); err != nil {
				log("FDC cerrado: %v", err)
				return
			}
			n := binary.BigEndian.Uint32(hdr[0:4])
			alg := binary.BigEndian.Uint16(hdr[4:6])
			if alg == 1 {
				io.ReadFull(c, make([]byte, 16))
			}
			body := make([]byte, n)
			if _, err := io.ReadFull(c, body); err != nil {
				log("FDC lectura: %v", err)
				return
			}
			log("<< (alg=%d) %s", alg, string(body))
			select {
			case respuestas <- string(body):
			default:
			}
		}
	}()
	// LogOn: probar variantes hasta que una dé Success
	variantes := []struct {
		nombre, ver string
		xsd         bool
	}{
		{"ifver=" + ifver + " con xsi", ifver, true},
		{"ifver=" + ifver + " sin xsi", ifver, false},
		{"ifver=01.00", "01.00", false},
		{"ifver=00.07", "00.07", false},
		{"ifver=00.05", "00.05", false},
		{"ifver=1.01", "1.01", false},
	}
	ok := false
	for i, v := range variantes {
		x := fdcLogOn(app, ws, fmt.Sprintf("L%04d", i+1), v.ver, v.xsd)
		log("LogOn variante %q enviando: %s", v.nombre, x)
		fdcEnviar(c, x)
		select {
		case r := <-respuestas:
			if strings.Contains(r, `OverallResult="Success"`) {
				log("LogOn OK con variante %q", v.nombre)
				ok = true
			}
		case <-time.After(2 * time.Second):
			log("sin respuesta")
		}
		if ok {
			break
		}
	}
	if !ok {
		log("LogOn no tuvo exito en ninguna variante; se detiene")
		return
	}
	pasos := []struct{ tipo, cuerpo string }{
		{"VersionInfo", ""},
		{"GetCountrySettings", ""},
		{"GetProductTable", ""},
		{"GetModeTable", ""},
		{"GetDSPConfiguration", ""},
		{"GetTLGConfiguration", ""},
		{"GetFPState", `<DeviceClass Type="FP" DeviceID="*"/>`},
		{"GetAvailableFuelSaleTrxs", `<DeviceClass Type="FP" DeviceID="*"/>`},
		{"GetTotals", `<DeviceClass Type="FP" DeviceID="*" NozzleNo="*"/>`},
		// Lecturas para verificar formatos que el POS asume (solo lectura)
		{"GetFuelSaleTrxDetails", `<DeviceClass Type="FP" DeviceID="1"/><TransactionSeqNo>*</TransactionSeqNo>`},
		{"GetFuelSaleTrxDetails", `<DeviceClass Type="FP" DeviceID="1"/><TransactionSeqNo>1</TransactionSeqNo>`},
	}
	for i, p := range pasos {
		x := fdcSolicitud(p.tipo, app, ws, fmt.Sprintf("%05d", i+1), p.cuerpo)
		log(">> %s", p.tipo)
		fdcEnviar(c, x)
		time.Sleep(900 * time.Millisecond)
	}
	if escribir != "" {
		// SOLO LABORATORIO: cambia el precio y lo restaura. Cada paso queda en el log.
		pruebaPrecio(c, app, ws, escribir, restaurar)
	}
	if escuchar > 0 {
		log("Escuchando %d s (enviando POSReady cada 10 s)...", escuchar)
		fin := time.Now().Add(time.Duration(escuchar) * time.Second)
		tipos := []string{"POS_Ready"} // confirmado en Fusion 5.9.9: "POSReady" es rechazado
		n := 0
		for time.Now().Before(fin) {
			t := tipos[(n/2)%len(tipos)] // cada tipo se prueba 2 veces seguidas
			n++
			x := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" ?>
<FDCMessage MessageType="%s" ApplicationSender="%s" WorkstationID="%s" MessageID="%d" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><POSdata><POSTimeStamp>%s</POSTimeStamp></POSdata></FDCMessage>`, t, app, ws, n, time.Now().Format("2006-01-02T15:04:05"))
			log(">> %s #%d", t, n)
			fdcEnviar(c, x)
			time.Sleep(10 * time.Second)
		}
	}
	fdcEnviar(c, fdcSolicitud("LogOff", app, ws, "99999", ""))
	time.Sleep(time.Second)
}

func puertos(host string) {
	for _, p := range []int{3011, 4710, 3487, 5100, 80, 443, 8080, 22, 10001} {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, p), 1500*time.Millisecond)
		if err == nil {
			log("puerto %d ABIERTO", p)
			c.Close()
		} else {
			log("puerto %d cerrado/filtrado", p)
		}
	}
}

func main() {
	host := flag.String("host", "192.168.1.20", "IP del Fusion")
	modo := flag.String("modo", "puertos", "puertos | router | fdc")
	puerto := flag.Int("puerto", 0, "puerto (por defecto 3011 router, 4710 fdc)")
	app := flag.String("app", "POS1", "ApplicationSender (FDC)")
	ws := flag.String("ws", "POS01", "WorkstationID (FDC)")
	escuchar := flag.Int("escuchar", 0, "segundos escuchando eventos")
	ifver := flag.String("ifver", "1.0", "InterfaceVersion para LogOn (FDC)")
	abrir := flag.Bool("abrir", false, "router: abre los surtidores (solo laboratorio)")
	escribir := flag.String("escribir-precio", "", "fdc, SOLO LABORATORIO: ChangeFuelPrice con prod=precio[,prod=precio]")
	restaurar := flag.String("restaurar", "", "fdc: valores a restaurar tras -escribir-precio (prod=precio,...)")
	flag.Parse()
	logf, _ = os.Create("sonda.log")
	log("%s", version)
	defer logf.Close()
	switch *modo {
	case "puertos":
		puertos(*host)
	case "router":
		p := *puerto
		if p == 0 {
			p = 3011
		}
		router(*host, p, *escuchar, *abrir)
	case "fdc":
		p := *puerto
		if p == 0 {
			p = 4710
		}
		fdc(*host, p, *app, *ws, *escuchar, *ifver, *escribir, *restaurar)
	default:
		fmt.Println("modo desconocido")
	}
}
