package main

import (
	"embed"
	"io/fs"
	"net/http"
)

// El panel de estación es estático (HTML + CSS + JS sin paso de compilación) y viaja dentro del binario del POS:
// una sola pieza que instalar. Habla con la misma API /v1 que la app de pista.
//
//go:embed panel
var panelFS embed.FS

// seguridad: sin scripts ni estilos en línea, sin frames, sin terceros.
func cabecerasPanel(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

// montarPanel sirve el panel en /panel/ y redirige la raíz.
func montarPanel(mux *http.ServeMux) {
	sub, err := fs.Sub(panelFS, "panel")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /panel/", cabecerasPanel(http.StripPrefix("/panel/", http.FileServerFS(sub))))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/panel/", http.StatusFound)
	})
}
