package router

import (
	"bufio"
	"bytes"
	"reflect"
	"testing"
)

func TestEjemploDelManual(t *testing.T) {
	got := string(Codificar(Mensaje{Tipo: "POST", Evento: "REQ_PUMP_STATUS_ID_003"}))
	if want := "00035|5|2||POST|REQ_PUMP_STATUS_ID_003||||^"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestIdaYVuelta(t *testing.T) {
	m := Mensaje{Usuario: "u", Tipo: "POST", Evento: "REQ_PUMP_GET_INFO_ID_001", Destino: "FCC", Origen: "POS1", Params: []string{"PC=sonda", "MID=1"}}
	b := Codificar(m)
	b = append(b, Codificar(Mensaje{Tipo: "POST", Evento: "EVT_X"})...) // dos marcos seguidos
	r := bufio.NewReader(bytes.NewReader(b))
	got, err := Leer(r)
	if err != nil || !reflect.DeepEqual(got, m) {
		t.Fatalf("%+v %v", got, err)
	}
	got, err = Leer(r)
	if err != nil || got.Evento != "EVT_X" || len(got.Params) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestMarcoInvalido(t *testing.T) {
	for _, s := range []string{"abcde|5|2||POST|X||||^", "00010|5|2||", "99999999|"} {
		if _, err := Leer(bufio.NewReader(bytes.NewReader([]byte(s)))); err == nil {
			t.Errorf("%q debía fallar", s)
		}
	}
	if _, err := Interpretar("5|2||POST|^"); err == nil {
		t.Error("cuerpo corto debía fallar")
	}
}
