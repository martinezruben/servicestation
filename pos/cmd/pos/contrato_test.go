package main

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// El contrato (contratos/openapi.yaml) y las rutas del código no pueden divergir:
// toda ruta del código está documentada y toda ruta documentada existe (salvo las marcadas x-implementado: false).
func TestContratoCoincideConElCodigo(t *testing.T) {
	yaml, err := os.ReadFile("../../../contratos/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]bool{}
	pendientes := map[string]bool{}
	var ruta, metodo string
	reRuta := regexp.MustCompile(`^  (/\S+):$`)
	reMet := regexp.MustCompile(`^    (get|post|put|patch|delete):$`)
	for _, l := range strings.Split(string(yaml), "\n") {
		if m := reRuta.FindStringSubmatch(l); m != nil {
			ruta, metodo = m[1], ""
		} else if m := reMet.FindStringSubmatch(l); m != nil {
			metodo = strings.ToUpper(m[1])
			doc[metodo+" "+ruta] = true
		} else if strings.TrimSpace(l) == "x-implementado: false" && metodo != "" {
			pendientes[metodo+" "+ruta] = true
		}
	}
	var codigo = map[string]bool{}
	for _, f := range []string{"api.go", "ws.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`HandleFunc\("(\w+) (/v1[^"]*)"`).FindAllStringSubmatch(string(src), -1) {
			codigo[m[1]+" "+m[2]] = true
		}
	}
	var sinDoc, sinCodigo []string
	for k := range codigo {
		if !doc[k] {
			sinDoc = append(sinDoc, k)
		}
	}
	for k := range doc {
		if !codigo[k] && !pendientes[k] {
			sinCodigo = append(sinCodigo, k)
		}
	}
	sort.Strings(sinDoc)
	sort.Strings(sinCodigo)
	if len(sinDoc) > 0 {
		t.Errorf("rutas del código que faltan en el contrato: %v", sinDoc)
	}
	if len(sinCodigo) > 0 {
		t.Errorf("rutas del contrato que no existen en el código (márcalas x-implementado: false si están pendientes): %v", sinCodigo)
	}
	for k := range pendientes {
		if codigo[k] {
			t.Errorf("%s está marcada pendiente pero ya existe: quita x-implementado", k)
		}
	}
}
