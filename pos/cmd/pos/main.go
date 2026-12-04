package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"estacion/pos/internal/acceso"
	"estacion/pos/internal/almacen"
	"estacion/pos/internal/fdc"
	"estacion/pos/internal/servicio"
	"estacion/pos/internal/sincronizacion"
	"estacion/pos/internal/tg"
)

func abrirAcceso(ruta string) (*almacen.Almacen, *acceso.Servicio, error) {
	alm, err := almacen.Abrir(ruta)
	if err != nil {
		return nil, nil, err
	}
	acc, err := acceso.Nuevo(alm.DB())
	if err != nil {
		alm.Cerrar()
		return nil, nil, err
	}
	return alm, acc, nil
}

// admin: instalación inicial, con acceso físico a la base de datos.
//
//	pos admin primer-gerente -db pos.db -nombre "Ruben"
//	pos admin nueva-terminal -db pos.db -nombre "Pista 1" -tipo pista
func admin(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "uso: pos admin primer-gerente|nueva-terminal|codigo-terminal [-db archivo] -nombre N [-tipo pista|caja|panel] [-id T]")
		return 2
	}
	fs := flag.NewFlagSet(args[0], flag.ExitOnError)
	db := fs.String("db", "pos.db", "archivo de base de datos")
	nombre := fs.String("nombre", "", "nombre")
	tipo := fs.String("tipo", "pista", "tipo de terminal")
	id := fs.String("id", "", "id de la terminal (codigo-terminal)")
	fs.Parse(args[1:])
	alm, acc, err := abrirAcceso(*db)
	if err != nil {
		fmt.Fprintln(os.Stderr, "base de datos:", err)
		return 1
	}
	defer alm.Cerrar()
	switch args[0] {
	case "primer-gerente":
		pin, err := acc.PrimerGerente(*nombre)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		fmt.Printf("Gerente %q creado.\nPIN temporal: %s\n(se muestra una sola vez; el sistema pedirá cambiarlo en el primer ingreso)\n", *nombre, pin)
	case "nueva-terminal":
		t, clave, err := acc.NuevaTerminal(*nombre, *tipo)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		fmt.Printf("Terminal %q (%s) registrada. id=%s\nClave: %s\n(se muestra una sola vez; se envía en la cabecera X-Terminal-Key)\n", t.Nombre, t.Tipo, t.ID, clave)
	case "codigo-terminal":
		// código de registro de 6 dígitos (para registrar el primer panel, antes de poder entrar); -id de la terminal dada de alta en el BOS
		codigo, vence, err := acc.CodigoLocal(*id)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		fmt.Printf("Código de registro: %s\n(vale hasta %s, un solo uso, 5 intentos; se teclea en la terminal)\n", codigo, vence.Local().Format("15:04:05"))
	default:
		fmt.Fprintln(os.Stderr, "comando desconocido:", args[0])
		return 2
	}
	return 0
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "admin" {
		os.Exit(admin(os.Args[2:]))
	}
	fcc := flag.String("fcc", "192.168.1.20:4710", "dirección del Fusion (FDC)")
	db := flag.String("db", "pos.db", "archivo de base de datos")
	http_ := flag.String("http", "127.0.0.1:8080", "dirección de la API")
	hostURL := flag.String("host-url", "", "URL del host maestro (https; vacío = sin sincronización)")
	hostClave := flag.String("host-clave-archivo", "", "archivo con la clave de la estación para el host")
	hostSecretoPIN := flag.String("host-secreto-pin-archivo", "", "archivo con el secreto común de la cadena para verificar los PIN (obligatorio con -host-url; mínimo 16 bytes)")
	tgDir := flag.String("tg", "", "dirección de la TG Veeder-Root (host:puerto, típicamente :10001; vacío = sin TG)")
	estacion := flag.String("estacion", "", "id de la estación ante el host")
	fdcDetalle := flag.Bool("fdc-detalle", false, "registra cada mensaje FDC recibido y cada latido (diagnóstico)")
	latidoModo := flag.String("fdc-latido", "", "diagnóstico del latido FDC: eco | tiempo | barrido | rapido | peticion | sr | sr2 (combinables con +)")
	flag.Parse()
	fdc.ModoLatido = *latidoModo
	nivel := slog.LevelInfo
	if *fdcDetalle {
		nivel = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: nivel}))
	alm, acc, err := abrirAcceso(*db)
	if err != nil {
		log.Error("base de datos", "err", err)
		os.Exit(1)
	}
	fdc.Registro = log
	svc := servicio.Nuevo(servicio.Config{DirFCC: *fcc, App: "POS1", WS: "POS01"}, alm, log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go svc.Arrancar(ctx)
	var opciones []opcionAPI
	if *hostURL != "" {
		clave, err := os.ReadFile(*hostClave)
		if err != nil {
			log.Error("clave del host", "err", err)
			os.Exit(1)
		}
		secreto, err := os.ReadFile(*hostSecretoPIN)
		if err != nil {
			log.Error("secreto de PIN de la cadena (-host-secreto-pin-archivo)", "err", err)
			os.Exit(1)
		}
		if err := acc.UsarSecretoCadena([]byte(strings.TrimSpace(string(secreto)))); err != nil {
			log.Error("secreto de PIN de la cadena", "err", err)
			os.Exit(1)
		}
		acc.ActivarModoBOS() // con host, usuarios/perfiles/PIN los manda el BOS
		sinc, err := sincronizacion.Nuevo(sincronizacion.Config{URL: *hostURL, Clave: strings.TrimSpace(string(clave)), Estacion: *estacion, Directorio: acc}, svc, alm, log)
		if err != nil {
			log.Error("sincronización", "err", err)
			os.Exit(1)
		}
		go sinc.Ejecutar(ctx)
		opciones = append(opciones, conSync(sinc.Estado))
	}

	if *tgDir != "" {
		mon := tg.NuevoMonitor(tg.TLS{Dir: *tgDir}, 30*time.Second, log)
		go mon.Ejecutar(ctx)
		opciones = append(opciones, conTanques(mon.Estado))
	}

	srv := &http.Server{Addr: *http_, Handler: nuevaAPI(svc, acc, opciones...), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Shutdown(context.Background())
	}()
	log.Info("POS escuchando", "http", *http_, "fcc", *fcc)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("http", "err", err)
	}
}
