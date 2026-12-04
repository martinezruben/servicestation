package com.estacion.terminal.data

import kotlinx.coroutines.flow.Flow

/** Evento en vivo del POS (`/v1/eventos`). `ventaId` solo viene en `venta.estado`. */
data class EventoPos(val tipo: String, val ventaId: String? = null)

/** Lo único que la app sabe del mundo: el POS de la estación. La app pide; el POS decide. */
interface Pos {
    suspend fun estado(): Boolean
    suspend fun abrirSesion(pin: String): Sesion
    suspend fun cambiarPin(actual: String, nuevo: String)
    suspend fun cerrarSesion()
    suspend fun caras(): List<Cara>
    suspend fun precios(): List<Precio>
    suspend fun ultimaVenta(): Venta?
    suspend fun crearVenta(requestId: String, cara: Int, producto: Int, formaPago: String, monto: Double): Venta
    suspend fun venta(id: String): Venta
    suspend fun cobrar(id: String): Venta
    suspend fun cancelar(id: String): Venta

    /** Flujo de eventos; termina (o falla) si el socket cae: quien lo consume reconecta y vuelve a leer por REST. */
    fun eventos(): Flow<EventoPos>
}
