package com.estacion.terminal

import app.cash.paparazzi.DeviceConfig
import app.cash.paparazzi.Paparazzi
import com.estacion.terminal.data.*
import com.estacion.terminal.domain.*
import com.estacion.terminal.printing.SinImpresora
import com.estacion.terminal.ui.PantallaTerminal
import com.estacion.terminal.ui.TemaTerminal
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import org.junit.Rule
import org.junit.Test

/** Capturas reales de la interfaz (Paparazzi, sin dispositivo): build/reports/paparazzi. No comparan; sirven para revisar el diseño. */
class CapturasTest {
    @get:Rule val paparazzi = Paparazzi(deviceConfig = DeviceConfig.PIXEL_5.copy(screenHeight = 2200, softButtons = false))

    private val pos = object : Pos {
        override suspend fun estado() = true
        override suspend fun abrirSesion(pin: String) = error("")
        override suspend fun cambiarPin(actual: String, nuevo: String) {}
        override suspend fun cerrarSesion() {}
        override suspend fun caras() = emptyList<Cara>()
        override suspend fun precios() = emptyList<Precio>()
        override suspend fun ultimaVenta(): Venta? = null
        override suspend fun crearVenta(requestId: String, cara: Int, producto: Int, formaPago: String, monto: Double) = error("")
        override suspend fun venta(id: String) = error("")
        override suspend fun cobrar(id: String) = error("")
        override suspend fun cancelar(id: String) = error("")
        override fun eventos(): Flow<EventoPos> = emptyFlow()
    }
    private val ctl = Controlador(pos, CoroutineScope(Dispatchers.Unconfined), AlmacenMemoria(), SinImpresora)

    private val sesion = Sesion("t", Usuario("u1", "Juan"), "T2", listOf("venta.crear", "venta.cobrar"))
    private val precios = listOf(Precio(3, "Regular", 268.5, "2026-12-04T10:00:00Z"), Precio(6, "Premium", 291.4), Precio(8, "Diesel", 233.9))
    private val caras = (1..20).map { Cara(it, "FDC_READY", it in setOf(3, 4, 8, 13), it !in setOf(3, 4, 8, 11, 13, 16, 17, 19)) }
    private val base = Estado(sesion = sesion, fusionConectado = true, estacion = "Estación Central", precios = precios, caras = caras)

    private fun foto(nombre: String, e: Estado) = paparazzi.snapshot(name = nombre) { TemaTerminal { PantallaTerminal(e, ctl) {} } }
    private val vta = Venta("v1", 1, "ABIERTA", "efectivo", 0.0, 0.0, 268.5, producto = 3, montoPedido = 1000.0, creada = "2026-12-04T22:10:00Z")

    @Test fun pantallas() {
        foto("01-pin", Estado(pantalla = Pantalla.PIN, estacion = "Estación Central", fusionConectado = true))
        foto("02-inicio", base.copy(pantalla = Pantalla.INICIO, ultima = Venta("v0", 8, "CERRADA", "efectivo", 1000.0, 3.724, 268.5, producto = 3, creada = "2026-12-04T22:41:00Z")))
        foto("03-precios", base.copy(pantalla = Pantalla.PRECIOS))
        foto("04-surtidor", base.copy(pantalla = Pantalla.FLUJO, paso = 1, borrador = Borrador(cara = 1)))
        foto("05-producto", base.copy(pantalla = Pantalla.FLUJO, paso = 2, borrador = Borrador(cara = 1, producto = 3)))
        foto("06-pago", base.copy(pantalla = Pantalla.FLUJO, paso = 3, borrador = Borrador(cara = 1, producto = 3, pago = "efectivo")))
        foto("07-monto", base.copy(pantalla = Pantalla.FLUJO, paso = 4, borrador = Borrador(cara = 1, producto = 3, entrada = "1000", monto = 1000.0)))
        foto("08-confirmar", base.copy(pantalla = Pantalla.FLUJO, paso = 5, borrador = Borrador(cara = 1, producto = 3, entrada = "1000", monto = 1000.0)))
        foto("09-despachando", base.copy(pantalla = Pantalla.SEGUIMIENTO, venta = vta.copy(estado = "DESPACHANDO", monto = 540.0, volumen = 2.011)))
        foto("10-cobrar", base.copy(pantalla = Pantalla.SEGUIMIENTO, venta = vta.copy(estado = "COLGADA", monto = 1000.0, volumen = 3.724)))
        foto("11-listo", base.copy(pantalla = Pantalla.SEGUIMIENTO, impresion = Impresion.IMPRESA, venta = vta.copy(estado = "CERRADA", monto = 1000.0, volumen = 3.724)))
    }
}
