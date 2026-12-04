package com.estacion.terminal.domain

import com.estacion.terminal.data.ErrorPos
import com.estacion.terminal.data.Estados
import com.estacion.terminal.data.Pos
import com.estacion.terminal.data.SinConexion
import com.estacion.terminal.data.Sesion
import com.estacion.terminal.data.Venta
import com.estacion.terminal.data.Cara
import com.estacion.terminal.data.Precio
import com.estacion.terminal.printing.EstadoImpresora
import com.estacion.terminal.printing.ReceiptPrinter
import com.estacion.terminal.printing.Recibo58
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import java.util.UUID

enum class Pantalla { SIN_CONEXION, PIN, CAMBIO_PIN, INICIO, NUEVA_VENTA, SEGUIMIENTO }
enum class Impresion { NINGUNA, IMPRIMIENDO, IMPRESA, FALLO }

data class Borrador(val cara: Int? = null, val producto: Int? = null, val pago: String = "efectivo", val monto: Double? = null) {
    val completo get() = cara != null && producto != null && monto != null && monto > 0 && monto <= MONTO_MAXIMO

    companion object { const val MONTO_MAXIMO = 100_000.0 }
}

/** Un solo objeto inmutable por pantalla; la interfaz solo lo lee. */
data class Estado(
    val pantalla: Pantalla = Pantalla.SIN_CONEXION,
    val ocupado: Boolean = false,
    val mensaje: String? = null,
    val sesion: Sesion? = null,
    val fusionConectado: Boolean = false,
    val ultima: Venta? = null,
    val caras: List<Cara> = emptyList(),
    val precios: List<Precio> = emptyList(),
    val borrador: Borrador = Borrador(),
    val venta: Venta? = null,
    val reconectando: Boolean = false,
    val impresion: Impresion = Impresion.NINGUNA,
) {
    val puedeVender get() = fusionConectado && sesion?.puede("venta.crear") == true
    val puedeCobrar get() = sesion?.puede("venta.cobrar") == true
    fun nombreProducto(id: Int?) = precios.firstOrNull { it.producto == id }?.nombre ?: id?.let { "Producto $it" } ?: ""
}

/** Guarda solo el id de la venta en curso, para retomarla si el equipo se reinicia (§6). */
interface Almacen {
    var ventaEnCurso: String?
}

class AlmacenMemoria : Almacen { override var ventaEnCurso: String? = null }

/**
 * Máquina de pantallas de la terminal de pista. No calcula montos ni estados: muestra lo que informa el POS
 * y ante cualquier duda lo vuelve a preguntar.
 */
class Controlador(
    private val pos: Pos,
    private val scope: CoroutineScope,
    private val almacen: Almacen = AlmacenMemoria(),
    private val impresora: ReceiptPrinter,
    private val nombreEstacion: String = "ESTACION",
    private val ahora: () -> String = { "" },
    private val nuevoId: () -> String = { UUID.randomUUID().toString() },
    private val sondeoMs: Long = 1500,
    /** Con el WebSocket vivo el sondeo es solo respaldo. */
    private val sondeoRespaldoMs: Long = 10_000,
    private val reconexionMs: Long = 2_000,
) {
    private val _e = MutableStateFlow(Estado())
    val estado: StateFlow<Estado> = _e.asStateFlow()

    /** request_id del intento de venta en curso: se conserva al reintentar y se renueva si el operario cambia algo. */
    private var intentoId: String? = null
    private var seguimiento: Job? = null
    private var escucha: Job? = null

    private fun msg(e: Exception) = when (e) {
        is SinConexion -> "Sin conexión con el POS"
        is ErrorPos -> if (e.codigo == 429) "Terminal bloqueada. Intente en ${e.reintentarEnSeg ?: 60} s" else e.message ?: "Error"
        else -> e.message ?: "Error"
    }

    /** Arranque y reintento de conexión: sin POS no se inician ventas. */
    fun iniciar() = scope.launch {
        _e.update { it.copy(ocupado = true, mensaje = null) }
        try {
            val fusion = pos.estado()
            _e.update { it.copy(fusionConectado = fusion, pantalla = if (it.sesion == null) Pantalla.PIN else it.pantalla, ocupado = false) }
        } catch (e: Exception) {
            _e.update { it.copy(pantalla = Pantalla.SIN_CONEXION, ocupado = false, mensaje = msg(e)) }
        }
    }

    fun entrar(pin: String) = scope.launch {
        _e.update { it.copy(ocupado = true, mensaje = null) }
        try {
            val s = pos.abrirSesion(pin)
            _e.update { it.copy(sesion = s) }
            if (s.pinTemporal) { _e.update { it.copy(pantalla = Pantalla.CAMBIO_PIN, ocupado = false) }; return@launch }
            alInicio()
        } catch (e: Exception) {
            _e.update { it.copy(ocupado = false, mensaje = if (e is ErrorPos && e.codigo == 401) "PIN incorrecto" else msg(e)) }
        }
    }

    fun cambiarPin(actual: String, nuevo: String) = scope.launch {
        _e.update { it.copy(ocupado = true, mensaje = null) }
        try {
            pos.cambiarPin(actual, nuevo)
            // el POS cierra las demás sesiones del usuario; la de esta terminal sigue: se pide el PIN de nuevo por seguridad
            pos.cerrarSesion()
            _e.update { it.copy(sesion = null, pantalla = Pantalla.PIN, ocupado = false, mensaje = "PIN cambiado. Entre con el nuevo PIN") }
        } catch (e: Exception) {
            _e.update { it.copy(ocupado = false, mensaje = msg(e)) }
        }
    }

    /** Inicio: si hay una venta propia en curso (guardada o del POS) se retoma; si no, se muestra la última. */
    private suspend fun alInicio() {
        try {
            val enCurso = almacen.ventaEnCurso?.let { runCatching { pos.venta(it) }.getOrNull() }
            if (enCurso != null && !enCurso.terminada) {
                _e.update { it.copy(venta = enCurso, pantalla = Pantalla.SEGUIMIENTO, ocupado = false, impresion = Impresion.NINGUNA) }
                seguir(enCurso.id)
                return
            }
            almacen.ventaEnCurso = null
            val ultima = pos.ultimaVenta()
            val fusion = pos.estado()
            _e.update { it.copy(pantalla = Pantalla.INICIO, ultima = ultima, fusionConectado = fusion, venta = null, ocupado = false, borrador = Borrador()) }
        } catch (e: Exception) {
            _e.update { it.copy(pantalla = Pantalla.INICIO, ocupado = false, mensaje = msg(e)) }
        }
    }

    fun nuevaVenta() = scope.launch {
        _e.update { it.copy(ocupado = true, mensaje = null) }
        try {
            val caras = pos.caras()
            val precios = pos.precios()
            intentoId = null
            _e.update { it.copy(pantalla = Pantalla.NUEVA_VENTA, caras = caras, precios = precios, borrador = Borrador(), ocupado = false) }
        } catch (e: Exception) {
            _e.update { it.copy(ocupado = false, mensaje = if (e is ErrorPos && e.codigo == 503) "El POS no tiene conexión con el surtidor" else msg(e)) }
        }
    }

    fun editar(cambio: (Borrador) -> Borrador) {
        intentoId = null  // otra venta distinta: request_id nuevo
        _e.update { it.copy(borrador = cambio(it.borrador), mensaje = null) }
    }

    fun volverInicio() = scope.launch { alInicio() }

    /** Confirmar: reserva la cara y preautoriza. Si la respuesta no llega se reenvía el MISMO request_id. */
    fun confirmar() = scope.launch {
        val b = _e.value.borrador
        if (!b.completo || _e.value.ocupado) return@launch
        val id = intentoId ?: nuevoId().also { intentoId = it }
        _e.update { it.copy(ocupado = true, mensaje = null) }
        try {
            val v = pos.crearVenta(id, b.cara!!, b.producto!!, b.pago, b.monto!!)
            intentoId = null
            if (v.estado == "FALLIDA") {
                _e.update { it.copy(ocupado = false, venta = null, mensaje = "El surtidor rechazó la autorización") }
                return@launch
            }
            almacen.ventaEnCurso = v.id
            _e.update { it.copy(venta = v, pantalla = Pantalla.SEGUIMIENTO, ocupado = false, impresion = Impresion.NINGUNA) }
            seguir(v.id)
        } catch (e: SinConexion) {
            // se conserva intentoId: el siguiente toque reenvía el mismo request_id
            _e.update { it.copy(ocupado = false, mensaje = "Sin respuesta del POS. Toque Confirmar para reintentar (no se duplica la venta)") }
        } catch (e: ErrorPos) {
            intentoId = null
            val texto = when (e.codigo) {
                409 -> "La cara se ocupó. Elija otra"
                503 -> "El POS no tiene conexión con el surtidor"
                else -> e.message ?: "Error"
            }
            // cara ocupada: vuelve al paso de elegir cara con la lista fresca
            val caras = if (e.codigo == 409) runCatching { pos.caras() }.getOrNull() else null
            _e.update { it.copy(ocupado = false, mensaje = texto, caras = caras ?: it.caras, borrador = if (e.codigo == 409) it.borrador.copy(cara = null) else it.borrador) }
        }
    }

    private fun seguir(id: String) {
        seguimiento?.cancel(); escucha?.cancel()
        val aviso = Channel<Unit>(Channel.CONFLATED)
        val enVivo = java.util.concurrent.atomic.AtomicBoolean(false)
        // Eventos: solo despiertan la lectura; el estado verdadero siempre se pregunta al POS por REST.
        escucha = scope.launch {
            while (isActive) {
                try {
                    pos.eventos().collect { ev ->
                        enVivo.set(true)
                        if (ev.tipo == "venta.estado" && (ev.ventaId == null || ev.ventaId == id)) aviso.trySend(Unit)
                    }
                } catch (_: Exception) { }
                enVivo.set(false)
                aviso.trySend(Unit)  // al reconectar se relee: pudo haber eventos perdidos
                delay(reconexionMs)
            }
        }
        seguimiento = scope.launch {
            while (true) {
                try {
                    val v = pos.venta(id)
                    _e.update { it.copy(venta = v, reconectando = false) }
                    if (v.terminada) { escucha?.cancel(); terminar(v); return@launch }
                } catch (e: SinConexion) {
                    _e.update { it.copy(reconectando = true) }  // el despacho no se afecta: el POS lo termina
                } catch (e: ErrorPos) {
                    _e.update { it.copy(mensaje = msg(e)) }
                }
                withTimeoutOrNull(if (enVivo.get()) sondeoRespaldoMs else sondeoMs) { aviso.receive() }
            }
        }
    }

    private suspend fun terminar(v: Venta) {
        almacen.ventaEnCurso = null
        if (v.estado == "CERRADA") imprimir()
    }

    fun cobrar() = scope.launch {
        val v = _e.value.venta ?: return@launch
        _e.update { it.copy(ocupado = true, mensaje = null) }
        try {
            val r = pos.cobrar(v.id)
            _e.update { it.copy(venta = r, ocupado = false) }
            if (r.terminada) terminar(r) else seguir(r.id)
        } catch (e: Exception) {
            _e.update { it.copy(ocupado = false, mensaje = msg(e)) }
        }
    }

    /** Cancelar solo antes de abrir el surtidor; después decide el POS (responde 409). */
    fun cancelar() = scope.launch {
        val v = _e.value.venta ?: return@launch
        if (!Estados.cancelable(v.estado)) return@launch
        _e.update { it.copy(ocupado = true, mensaje = null) }
        try {
            val r = pos.cancelar(v.id)
            _e.update { it.copy(venta = r, ocupado = false) }
            seguir(r.id)
        } catch (e: Exception) {
            _e.update { it.copy(ocupado = false, mensaje = if (e is ErrorPos && e.codigo == 409) "Ya no se puede cancelar: el surtidor está en uso" else msg(e)) }
        }
    }

    /** Imprime el comprobante de la venta cerrada. Si falla, la venta NO se revierte: se puede reintentar. */
    fun imprimir() = scope.launch {
        val s = _e.value
        val v = s.venta ?: return@launch
        _e.update { it.copy(impresion = Impresion.IMPRIMIENDO, mensaje = null) }
        try {
            when (val st = impresora.estado()) {
                EstadoImpresora.LISTA -> {}
                EstadoImpresora.SIN_PAPEL -> throw IllegalStateException("Sin papel: reponga y reintente")
                EstadoImpresora.TAPA_ABIERTA -> throw IllegalStateException("Tapa de la impresora abierta")
                EstadoImpresora.SOBRECALENTADA -> throw IllegalStateException("Impresora caliente: espere un momento")
                EstadoImpresora.NO_DISPONIBLE -> throw IllegalStateException("No hay impresora disponible ($st)")
            }
            impresora.imprimir(Recibo58.formatear(nombreEstacion, s.sesion?.usuario?.nombre ?: "", s.nombreProducto(s.borrador.producto), v, ahora()))
            _e.update { it.copy(impresion = Impresion.IMPRESA) }
        } catch (e: Exception) {
            _e.update { it.copy(impresion = Impresion.FALLO, mensaje = e.message ?: "Falló la impresión") }
        }
    }

    fun salir() = scope.launch {
        seguimiento?.cancel(); escucha?.cancel()
        runCatching { pos.cerrarSesion() }
        intentoId = null
        _e.value = Estado(pantalla = Pantalla.PIN, fusionConectado = _e.value.fusionConectado)
    }
}
