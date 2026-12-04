// Simulador de la TG (Veeder-Root TLS): responde el comando I20100 (inventario en tanque, formato computadora).
// Implementa su propio codificador, independiente del parser del POS. Uso:
//
//	bin/sim-tg -escuchar 127.0.0.1:10001 [-bajo 2] [-agua 3] [-mudo]
//
// -bajo N: el tanque N queda al 8 %. -agua N: el tanque N con 2.5 de agua. -mudo: acepta conexiones y no responde.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"strings"
	"time"
)

type tanque struct {
	n                                        int
	prod                                     string
	vol, tc, vacio, alt, agua, temp, volAgua float64
}

func tanques(bajo, agua int) []tanque {
	ts := []tanque{
		{1, "1", 7200, 7150, 2800, 54.2, 0.1, 82.1, 1},
		{2, "2", 5100, 5070, 4900, 41.0, 0.1, 81.4, 1},
		{3, "3", 9000, 8940, 3000, 63.8, 0.2, 83.0, 2},
	}
	for i := range ts {
		if ts[i].n == bajo {
			ts[i].vol, ts[i].tc, ts[i].vacio, ts[i].alt = 800, 795, 9200, 9
		}
		if ts[i].n == agua {
			ts[i].agua, ts[i].volAgua = 2.5, 38
		}
	}
	return ts
}

func respuesta(ts []tanque, ahora time.Time) []byte {
	var b bytes.Buffer
	b.WriteString("\x01I20100" + ahora.Format("0601021504") + "\n")
	for _, t := range ts {
		fmt.Fprintf(&b, "%02d%s0000%02d", t.n, t.prod, 7)
		for _, v := range []float64{t.vol, t.tc, t.vacio, t.alt, t.agua, t.temp, t.volAgua} {
			fmt.Fprintf(&b, "%08X", math.Float32bits(float32(v)))
		}
		b.WriteString("\n")
	}
	b.WriteString("&&0000\x03")
	return b.Bytes()
}

func main() {
	dir := flag.String("escuchar", "127.0.0.1:10001", "dirección")
	bajo := flag.Int("bajo", 0, "tanque con nivel bajo")
	agua := flag.Int("agua", 0, "tanque con agua alta")
	mudo := flag.Bool("mudo", false, "no responder")
	flag.Parse()
	l, err := net.Listen("tcp", *dir)
	if err != nil {
		log.Fatal(err)
	}
	log.Println("sim-tg en", l.Addr())
	for {
		c, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			defer c.Close()
			c.SetDeadline(time.Now().Add(10 * time.Second))
			l, err := bufio.NewReader(c).ReadString('\n')
			if err != nil || *mudo {
				return
			}
			if strings.TrimLeft(strings.TrimSpace(l), "\x01") == "I20100" {
				c.Write(respuesta(tanques(*bajo, *agua), time.Now()))
			} else {
				c.Write([]byte("\x019999FF1B\x03")) // comando no reconocido
			}
		}()
	}
}
