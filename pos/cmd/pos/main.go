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
	"syscall"
	"time"

	"estacion/pos/internal/acceso"
	"estacion/pos/internal/almacen"
	"estacion/pos/internal/servicio"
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
		fmt.Fprintln(os.Stderr, "uso: pos admin primer-gerente|nueva-terminal [-db archivo] -nombre N [-tipo pista|caja|panel]")
		return 2
	}
	fs := flag.NewFlagSet(args[0], flag.ExitOnError)
	db := fs.String("db", "pos.db", "archivo de base de datos")
	nombre := fs.String("nombre", "", "nombre")
	tipo := fs.String("tipo", "pista", "tipo de terminal")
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
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	alm, acc, err := abrirAcceso(*db)
	if err != nil {
		log.Error("base de datos", "err", err)
		os.Exit(1)
	}
	svc := servicio.Nuevo(servicio.Config{DirFCC: *fcc, App: "POS1", WS: "POS01"}, alm, log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go svc.Arrancar(ctx)

	srv := &http.Server{Addr: *http_, Handler: nuevaAPI(svc, acc), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		srv.Shutdown(context.Background())
	}()
	log.Info("POS escuchando", "http", *http_, "fcc", *fcc)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("http", "err", err)
	}
}
