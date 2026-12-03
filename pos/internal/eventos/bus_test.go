package eventos

import "testing"

func TestSecuenciaYReenvio(t *testing.T) {
	b := Nuevo(10)
	for i := 0; i < 5; i++ {
		b.Publicar("x", "", i)
	}
	s, atr, perdido := b.Suscribir(2)
	defer s.Cerrar()
	if perdido || len(atr) != 3 || atr[0].Seq != 3 || atr[2].Seq != 5 {
		t.Fatalf("atrasados=%+v perdido=%v", atr, perdido)
	}
	b.Publicar("y", "", nil)
	if e := <-s.C; e.Seq != 6 || e.Tipo != "y" {
		t.Fatalf("%+v", e)
	}
}

func TestDesdeCeroEmpiezaAhora(t *testing.T) {
	b := Nuevo(10)
	b.Publicar("x", "", nil)
	s, atr, perdido := b.Suscribir(0)
	defer s.Cerrar()
	if len(atr) != 0 || perdido {
		t.Fatal("no debe reenviar historia")
	}
}

func TestHistoriaOlvidada(t *testing.T) {
	b := Nuevo(3)
	for i := 0; i < 10; i++ {
		b.Publicar("x", "", i)
	}
	s, atr, perdido := b.Suscribir(2) // se olvidaron 3..7
	defer s.Cerrar()
	if !perdido || len(atr) != 3 || atr[0].Seq != 8 {
		t.Fatalf("atrasados=%+v perdido=%v", atr, perdido)
	}
	s2, atr2, perdido2 := b.Suscribir(7) // 8..10 siguen
	defer s2.Cerrar()
	if perdido2 || len(atr2) != 3 {
		t.Fatalf("atrasados=%+v perdido=%v", atr2, perdido2)
	}
}

func TestConsumidorLentoSeCorta(t *testing.T) {
	b := Nuevo(1000)
	s, _, _ := b.Suscribir(0)
	for i := 0; i < 300; i++ { // buffer de 256
		b.Publicar("x", "", i)
	}
	n := 0
	for range s.C {
		n++
	}
	if n != 256 {
		t.Fatalf("recibió %d", n)
	}
	s.Cerrar() // idempotente
}
