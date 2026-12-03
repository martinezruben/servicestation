package almacen

import "database/sql"

// SyncGet / SyncSet guardan el estado de la sincronización con el host (p. ej. el cursor).
func (a *Almacen) SyncGet(k string) (string, error) {
	var v string
	err := a.db.QueryRow(`SELECT v FROM sync_kv WHERE k=?`, k).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (a *Almacen) SyncSet(k, v string) error {
	_, err := a.db.Exec(`INSERT INTO sync_kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
	return err
}

// ReportesPendientes devuelve las órdenes del host cuyo estado actual el host aún no confirmó (ack).
// Se reenvían en cada sincronización hasta que llegue el ack, así un corte no pierde resultados.
func (a *Almacen) ReportesPendientes(limite int) ([]*OrdenPrecio, error) {
	if limite <= 0 {
		limite = 50
	}
	return a.consultarOrdenes(`SELECT `+colsOrden+` FROM ordenes_precio o
		WHERE origen='host' AND NOT EXISTS (SELECT 1 FROM sync_reportes r WHERE r.orden_id=o.id AND r.estado=o.estado)
		ORDER BY recibida, rowid LIMIT ?`, limite)
}

// MarcarReportado registra que el host confirmó (id, estado).
func (a *Almacen) MarcarReportado(id, estado string) error {
	_, err := a.db.Exec(`INSERT OR IGNORE INTO sync_reportes(orden_id,estado,ts) VALUES(?,?,?)`, id, estado, ahora())
	return err
}
