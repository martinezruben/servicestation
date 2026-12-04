package fdc

import (
	"encoding/xml"
	"testing"
)

// Formato de GetDSPConfiguration copiado de la respuesta real del Fusion: el nombre viene en ProductName.
func TestDSPTraeNombreDelProducto(t *testing.T) {
	x := `<ServiceResponse RequestType="GetDSPConfiguration"><FDCdata><DeviceClass Type="DSP" DeviceID="1">
	<Product ProductNo="3" ProductName="Gasolina Excellium" ProductColour="FF0000"><FuelPrice ModeNo="1">999.9</FuelPrice></Product>
	</DeviceClass></FDCdata></ServiceResponse>`
	var d xmlDSP
	if err := xml.Unmarshal([]byte(x), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.DSP) != 1 || len(d.DSP[0].P) != 1 || d.DSP[0].P[0].Nombre != "Gasolina Excellium" {
		t.Fatalf("no leyó ProductName: %+v", d)
	}
}
