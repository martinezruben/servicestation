package main

import (
	"strings"
	"testing"
	"time"
)

func TestRespuestaTieneFormatoI20100(t *testing.T) {
	r := string(respuesta(tanques(2, 3), time.Date(2026, 12, 4, 10, 30, 0, 0, time.UTC)))
	if !strings.HasPrefix(r, "\x01I201002612041030\n") || !strings.HasSuffix(r, "&&0000\x03") {
		t.Fatalf("%q", r)
	}
	if n := strings.Count(r, "\n"); n != 4 {
		t.Fatalf("cabecera + 3 tanques = 4 saltos, hay %d", n)
	}
	// tanque 1: 7200.0 como float32 = 0x45E10000
	if !strings.Contains(r, "45E10000") {
		t.Fatalf("codificación del volumen: %q", r)
	}
}
