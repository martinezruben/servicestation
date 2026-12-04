package servicio

import (
	"errors"
	"estacion/pos/internal/almacen"
	"fmt"
	"sort"
	"strconv"
	"time"
)

// Zona de la estación: República Dominicana (UTC-4 todo el año, sin horario de verano).
var zonaRD = time.FixedZone("America/Santo_Domingo", -4*3600)

var ErrReporte = errors.New("reporte no válido")

// FilaReporte es una línea del reporte de ventas: ventas CERRADA agrupadas.
type FilaReporte struct {
	Clave   string  `json:"clave"`
	Nombre  string  `json:"nombre"`
	Ventas  int     `json:"ventas"`
	Volumen float64 `json:"volumen"`
	Monto   float64 `json:"monto"`
}

// Reporte es el resultado: filas ordenadas y totales. Desde/Hasta son fechas locales de la estación (ambas incluidas).
type Reporte struct {
	Agrupar string        `json:"agrupar"`
	Desde   string        `json:"desde"`
	Hasta   string        `json:"hasta"`
	Filas   []FilaReporte `json:"filas"`
	Total   FilaReporte   `json:"total"`
}

// Agrupaciones válidas de ReporteVentas.
var Agrupaciones = []string{"combustible", "cara", "pago", "operador", "turno", "dia"}

// ReporteVentas suma las ventas CERRADA entre dos fechas locales (YYYY-MM-DD, ambas incluidas, máximo 366 días).
// nombreOperador traduce el id de usuario (puede ser nil). Solo cuenta lo cobrado: nada en curso, cancelado ni fallido.
func (s *Servicio) ReporteVentas(desde, hasta, agrupar string, nombreOperador func(id string) string) (*Reporte, error) {
	d, err1 := time.ParseInLocation("2006-01-02", desde, zonaRD)
	h, err2 := time.ParseInLocation("2006-01-02", hasta, zonaRD)
	if err1 != nil || err2 != nil || h.Before(d) || h.Sub(d) > 366*24*time.Hour {
		return nil, fmt.Errorf("%w: fechas YYYY-MM-DD, hasta ≥ desde, máximo 366 días", ErrReporte)
	}
	valida := false
	for _, a := range Agrupaciones {
		valida = valida || a == agrupar
	}
	if !valida {
		return nil, fmt.Errorf("%w: agrupar debe ser uno de %v", ErrReporte, Agrupaciones)
	}
	vs, err := s.alm.VentasCerradas(d, h.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	nombres := map[int]string{}
	if ps, err := s.alm.Precios(); err == nil {
		for _, p := range ps {
			nombres[p.Producto] = p.Nombre
		}
	}
	acum := map[string]*FilaReporte{}
	r := &Reporte{Agrupar: agrupar, Desde: desde, Hasta: hasta, Filas: []FilaReporte{}}
	for _, v := range vs {
		var clave, nombre string
		switch agrupar {
		case "combustible":
			clave = strconv.Itoa(v.Producto)
			nombre = nombres[v.Producto]
			if nombre == "" {
				nombre = "Producto " + clave
			}
		case "cara":
			clave = fmt.Sprintf("%02d", v.Cara)
			nombre = "Cara " + clave
		case "pago":
			clave, nombre = v.FormaPago, v.FormaPago
		case "operador":
			clave, nombre = v.Operador, v.Operador
			if nombreOperador != nil {
				if n := nombreOperador(v.Operador); n != "" {
					nombre = n
				}
			}
			if clave == "" {
				clave, nombre = "-", "(sin operador)"
			}
		case "turno":
			clave, nombre = v.TurnoID, v.TurnoID
			if clave == "" {
				clave, nombre = "-", "(sin turno)"
			}
		case "dia":
			clave = v.Creada.In(zonaRD).Format("2006-01-02")
			nombre = clave
		}
		f := acum[clave]
		if f == nil {
			f = &FilaReporte{Clave: clave, Nombre: nombre}
			acum[clave] = f
		}
		f.Ventas++
		f.Volumen += v.Volumen
		f.Monto += v.Monto
		r.Total.Ventas++
		r.Total.Volumen += v.Volumen
		r.Total.Monto += v.Monto
	}
	for _, f := range acum {
		r.Filas = append(r.Filas, *f)
	}
	sort.Slice(r.Filas, func(i, j int) bool { return r.Filas[i].Clave < r.Filas[j].Clave })
	r.Total.Clave, r.Total.Nombre = "total", "Total"
	return r, nil
}

// CuadreTurno es el cuadre de un turno: lo vendido por combustible (de las ventas cobradas) y, por cara, lo vendido contra
// lo que avanzó el totalizador del Fusion. El totalizador se guarda por cara (suma de sus mangueras), así que la
// diferencia de lectura es por cara; por combustible solo hay lo vendido.
type CuadreTurno struct {
	Turno          *almacen.Turno `json:"turno"`
	PorCombustible []FilaReporte  `json:"por_combustible"`
}

func (s *Servicio) CuadreTurno(id string) (*CuadreTurno, error) {
	t, err := s.alm.Turno(id)
	if err != nil {
		return nil, err
	}
	ps, err := s.alm.VentasPorProducto(id)
	if err != nil {
		return nil, err
	}
	nombres := map[int]string{}
	if lista, err := s.alm.Precios(); err == nil {
		for _, p := range lista {
			nombres[p.Producto] = p.Nombre
		}
	}
	c := &CuadreTurno{Turno: t, PorCombustible: []FilaReporte{}}
	for _, p := range ps {
		n := nombres[p.Producto]
		if n == "" {
			n = "Producto " + strconv.Itoa(p.Producto)
		}
		c.PorCombustible = append(c.PorCombustible, FilaReporte{Clave: strconv.Itoa(p.Producto), Nombre: n, Ventas: p.Ventas, Volumen: p.Volumen, Monto: p.Monto})
	}
	return c, nil
}
