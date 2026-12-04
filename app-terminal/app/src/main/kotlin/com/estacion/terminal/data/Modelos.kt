package com.estacion.terminal.data

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class Usuario(val id: String, val nombre: String)

@Serializable
data class Sesion(
    val token: String = "",
    val usuario: Usuario,
    val terminal: String = "",
    val permisos: List<String> = emptyList(),
    @SerialName("pin_temporal") val pinTemporal: Boolean = false,
) {
    fun puede(permiso: String) = permiso in permisos
}

@Serializable
data class Cara(val cara: Int, val estado: String = "", val ocupada: Boolean = false, val disponible: Boolean = false)

@Serializable
data class Precio(val producto: Int, val nombre: String, val precio: Double, val actualizado: String = "")

@Serializable
data class Venta(
    val id: String,
    val cara: Int,
    val estado: String,
    @SerialName("forma_pago") val formaPago: String = "efectivo",
    val monto: Double = 0.0,
    val volumen: Double = 0.0,
    val precio: Double = 0.0,
    val anomalia: String? = null,
    val producto: Int = 0,
    @SerialName("monto_pedido") val montoPedido: Double = 0.0,
    val creada: String = "",
) {
    /** Estados en los que el POS ya no cambia la venta. */
    val terminada get() = estado in Estados.TERMINALES
}

object Estados {
    val TERMINALES = setOf("CERRADA", "CANCELADA", "FALLIDA")
    const val AUTORIZADA = "AUTORIZADA"
    const val COLGADA = "COLGADA"
    const val COBRANDO = "COBRANDO"

    /** Cancelar solo antes de abrir el surtidor (el POS decide el resto). */
    fun cancelable(estado: String) = estado == "CREADA" || estado == AUTORIZADA

    fun texto(estado: String) = when (estado) {
        "CREADA", "AUTORIZANDO" -> "Autorizando…"
        AUTORIZADA -> "Autorizada: levante la manguera"
        "ABIERTA" -> "Surtidor abierto"
        "DESPACHANDO" -> "Despachando…"
        COLGADA -> "Listo para cobrar"
        COBRANDO -> "Cobrando…"
        "CERRADA" -> "Venta cerrada"
        "CANCELANDO" -> "Cancelando…"
        "CANCELADA" -> "Venta cancelada"
        "FALLIDA" -> "Venta rechazada"
        else -> estado
    }
}

/** Error que el POS devolvió (HTTP >= 400). `reintentarEnSeg` viene de Retry-After (429). */
class ErrorPos(val codigo: Int, mensaje: String, val reintentarEnSeg: Int? = null) : Exception(mensaje)

/** No se pudo hablar con el POS (red caída, tiempo agotado). */
class SinConexion(causa: Throwable) : Exception("Sin conexión con el POS", causa)
