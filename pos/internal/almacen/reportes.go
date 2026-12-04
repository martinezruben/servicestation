package almacen

import (
	"time"
)

// VentaRep es lo mínimo de una venta cerrada que usan los reportes.
type VentaRep struct {
	Cara      int
	Producto  int
	FormaPago string
	Operador  string
	TurnoID   string
	Monto     float64
	Volumen   float64
	Creada    time.Time
}

// VentasCerradas devuelve las ventas CERRADA creadas en [desde, hasta). Las fechas se guardan como RFC3339Nano
// (sin ceros finales), así que no se comparan como texto: se acota por día UTC y se filtra con el instante exacto.
func (a *Almacen) VentasCerradas(desde, hasta time.Time) ([]VentaRep, error) {
	d0 := desde.UTC().AddDate(0, 0, -1).Format("2006-01-02")
	d1 := hasta.UTC().AddDate(0, 0, 1).Format("2006-01-02")
	rows, err := a.db.Query(`SELECT cara,producto,forma_pago,operador,turno_id,monto,volumen,creada FROM ventas
		WHERE estado='CERRADA' AND substr(creada,1,10) BETWEEN ? AND ? ORDER BY creada`, d0, d1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VentaRep
	for rows.Next() {
		var v VentaRep
		var c string
		if err := rows.Scan(&v.Cara, &v.Producto, &v.FormaPago, &v.Operador, &v.TurnoID, &v.Monto, &v.Volumen, &c); err != nil {
			return nil, err
		}
		v.Creada, _ = time.Parse(time.RFC3339Nano, c)
		if v.Creada.Before(desde) || !v.Creada.Before(hasta) {
			continue
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ProductoTotal es lo vendido (ventas CERRADA) de un producto.
type ProductoTotal struct {
	Producto int
	Ventas   int
	Volumen  float64
	Monto    float64
}

// VentasPorProducto suma las ventas CERRADA de un turno por producto.
func (a *Almacen) VentasPorProducto(turnoID string) ([]ProductoTotal, error) {
	rows, err := a.db.Query(`SELECT producto, COUNT(*), COALESCE(SUM(volumen),0), COALESCE(SUM(monto),0) FROM ventas
		WHERE turno_id=? AND estado='CERRADA' GROUP BY producto ORDER BY producto`, turnoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProductoTotal
	for rows.Next() {
		var p ProductoTotal
		if err := rows.Scan(&p.Producto, &p.Ventas, &p.Volumen, &p.Monto); err != nil {
			return nil, err
		}
		p.Volumen, p.Monto = redondear(p.Volumen), redondear(p.Monto)
		out = append(out, p)
	}
	return out, rows.Err()
}
