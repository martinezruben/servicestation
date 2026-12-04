package com.estacion.terminal

import com.estacion.terminal.data.*
import com.estacion.terminal.domain.*
import com.estacion.terminal.printing.EstadoImpresora
import com.estacion.terminal.printing.ReceiptPrinter
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import org.junit.Assert.*
import org.junit.Test

private class PosFalso : Pos {
    var fusion = true
    var caido = false
    var sesion = Sesion("tk", Usuario("u1", "Pedro"), "T1", listOf("venta.crear", "venta.cobrar"))
    var caras = listOf(Cara(1, "FDC_READY", false, true), Cara(2, "FDC_FUELLING", true, false))
    var ultima: Venta? = null
    var venta = Venta("v1", 1, "AUTORIZADA", monto = 0.0)
    val idsRecibidos = mutableListOf<String>()
    var fallosAlCrear = 0
    var errorCrear: ErrorPos? = null
    var cancelErr: ErrorPos? = null
    private fun red() { if (caido) throw SinConexion(java.io.IOException("x")) }
    override suspend fun estado(): Boolean { red(); return fusion }
    override suspend fun abrirSesion(pin: String): Sesion { red(); if (pin != "2468") throw ErrorPos(401, "pin"); return sesion }
    override suspend fun cambiarPin(actual: String, nuevo: String) { red() }
    override suspend fun cerrarSesion() {}
    override suspend fun caras() = caras.also { red() }
    override suspend fun precios() = listOf(Precio(3, "Regular", 268.5), Precio(6, "Diesel", 233.9))
    override suspend fun ultimaVenta() = ultima
    override suspend fun crearVenta(requestId: String, cara: Int, producto: Int, formaPago: String, monto: Double): Venta {
        idsRecibidos += requestId
        errorCrear?.let { throw it }
        if (fallosAlCrear-- > 0) throw SinConexion(java.io.IOException("x"))
        return venta
    }
    override suspend fun venta(id: String): Venta { red(); return venta }
    override suspend fun cobrar(id: String): Venta { venta = venta.copy(estado = "CERRADA"); return venta }
    val bus = kotlinx.coroutines.flow.MutableSharedFlow<EventoPos>(extraBufferCapacity = 8)
    override fun eventos() = bus
    override suspend fun cancelar(id: String): Venta { cancelErr?.let { throw it }; venta = venta.copy(estado = "CANCELADA"); return venta }
}

private class ImpresoraFalsa(var st: EstadoImpresora = EstadoImpresora.LISTA) : ReceiptPrinter {
    val impresos = mutableListOf<List<String>>()
    override suspend fun estado() = st
    override suspend fun imprimir(lineas: List<String>) { impresos += lineas }
}

@OptIn(ExperimentalCoroutinesApi::class)
class ControladorTest {
    private val ts = TestScope(StandardTestDispatcher())
    private val pos = PosFalso()
    private val imp = ImpresoraFalsa()
    private val alm = AlmacenMemoria()
    private var n = 0
    private fun ctl() = Controlador(pos, ts, alm, imp, "ESTACION", { "04/12/2026 10:00" }, { "id${++n}" }, sondeoMs = 100)
    private fun Controlador.paso() = ts.runCurrent()

    private fun Controlador.entrarYVender(monto: Double = 500.0) {
        iniciar(); paso(); entrar("2468"); paso(); nuevaVenta(); paso()
        editar { it.copy(cara = 1, producto = 3, monto = monto) }; confirmar(); paso()
    }

    @Test fun sinPosNoPermiteIniciarYReintentaSola() {
        pos.caido = true; val c = ctl(); c.iniciar(); c.paso()
        assertEquals(Pantalla.SIN_CONEXION, c.estado.value.pantalla)
        pos.caido = false; c.iniciar(); c.paso()
        assertEquals(Pantalla.PIN, c.estado.value.pantalla)
    }

    @Test fun pinIncorrectoMuestraMensajeYSeQuedaEnPin() {
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("0000"); c.paso()
        assertEquals(Pantalla.PIN, c.estado.value.pantalla); assertEquals("PIN incorrecto", c.estado.value.mensaje)
    }

    @Test fun pinTemporalObligaACambiarlo() {
        pos.sesion = pos.sesion.copy(pinTemporal = true)
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso()
        assertEquals(Pantalla.CAMBIO_PIN, c.estado.value.pantalla)
        c.cambiarPin("2468", "1357"); c.paso()
        assertEquals(Pantalla.PIN, c.estado.value.pantalla); assertNull(c.estado.value.sesion)
    }

    @Test fun elInicioMuestraLaUltimaVentaYNoVendeSinFusion() {
        pos.ultima = Venta("v0", 2, "CERRADA", monto = 1000.0); pos.fusion = false
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso()
        val e = c.estado.value
        assertEquals(Pantalla.INICIO, e.pantalla); assertEquals("v0", e.ultima?.id); assertFalse(e.puedeVender)
    }

    @Test fun sinPermisoVentaCrearNoPuedeVender() {
        pos.sesion = pos.sesion.copy(permisos = emptyList())
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso()
        assertFalse(c.estado.value.puedeVender)
    }

    @Test fun flujoCompletoVenderCobrarEImprimir() {
        val c = ctl(); c.entrarYVender()
        assertEquals(Pantalla.SEGUIMIENTO, c.estado.value.pantalla); assertEquals("v1", alm.ventaEnCurso)
        pos.venta = pos.venta.copy(estado = "COLGADA", monto = 500.0, volumen = 1.862, precio = 268.5)
        ts.advanceTimeBy(150); c.paso()
        assertEquals("COLGADA", c.estado.value.venta?.estado); assertTrue(c.estado.value.puedeCobrar)
        c.cobrar(); c.paso()
        assertEquals("CERRADA", c.estado.value.venta?.estado); assertNull(alm.ventaEnCurso)
        assertEquals(Impresion.IMPRESA, c.estado.value.impresion)
        val txt = imp.impresos.single().joinToString("\n")
        assertTrue(txt, txt.contains("500.00")); assertTrue(imp.impresos.single().all { it.length <= 32 })
        assertTrue(txt.contains("Regular"))
    }

    @Test fun reintentoPorRespuestaPerdidaUsaElMismoRequestIdYNoDuplica() {
        pos.fallosAlCrear = 1
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso(); c.nuevaVenta(); c.paso()
        c.editar { it.copy(cara = 1, producto = 3, monto = 500.0) }
        c.confirmar(); c.paso()
        assertEquals(Pantalla.FLUJO, c.estado.value.pantalla); assertNotNull(c.estado.value.mensaje)
        c.confirmar(); c.paso()
        assertEquals(Pantalla.SEGUIMIENTO, c.estado.value.pantalla)
        assertEquals(2, pos.idsRecibidos.size); assertEquals(pos.idsRecibidos[0], pos.idsRecibidos[1])
    }

    @Test fun cambiarElBorradorRenuevaElRequestId() {
        pos.fallosAlCrear = 1
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso(); c.nuevaVenta(); c.paso()
        c.editar { it.copy(cara = 1, producto = 3, monto = 500.0) }; c.confirmar(); c.paso()
        c.editar { it.copy(monto = 700.0) }; c.confirmar(); c.paso()
        assertNotEquals(pos.idsRecibidos[0], pos.idsRecibidos[1])
    }

    @Test fun caraOcupadaVuelveAElegirCara() {
        pos.errorCrear = ErrorPos(409, "cara ocupada")
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso(); c.nuevaVenta(); c.paso()
        c.editar { it.copy(cara = 1, producto = 3, monto = 500.0) }; c.confirmar(); c.paso()
        val e = c.estado.value
        assertEquals(Pantalla.FLUJO, e.pantalla); assertNull(e.borrador.cara); assertTrue(e.mensaje!!.contains("ocupó"))
    }

    @Test fun autorizacionRechazadaNoAbreSeguimiento() {
        pos.venta = pos.venta.copy(estado = "FALLIDA")
        val c = ctl(); c.entrarYVender()
        assertEquals(Pantalla.FLUJO, c.estado.value.pantalla); assertNull(alm.ventaEnCurso)
    }

    @Test fun montoInvalidoNoSeEnvia() {
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso(); c.nuevaVenta(); c.paso()
        c.editar { it.copy(cara = 1, producto = 3, monto = 100_001.0) }; c.confirmar(); c.paso()
        assertTrue(pos.idsRecibidos.isEmpty())
    }

    @Test fun perderLaConexionEnPlenaVentaMuestraReconectandoYSigue() {
        val c = ctl(); c.entrarYVender()
        pos.caido = true; ts.advanceTimeBy(150); c.paso()
        assertTrue(c.estado.value.reconectando)
        pos.caido = false; pos.venta = pos.venta.copy(estado = "DESPACHANDO", monto = 120.0); ts.advanceTimeBy(150); c.paso()
        assertFalse(c.estado.value.reconectando); assertEquals("DESPACHANDO", c.estado.value.venta?.estado)
    }

    @Test fun alReabrirRetomaLaVentaEnCurso() {
        alm.ventaEnCurso = "v1"; pos.venta = pos.venta.copy(estado = "DESPACHANDO")
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso()
        assertEquals(Pantalla.SEGUIMIENTO, c.estado.value.pantalla); assertEquals("v1", c.estado.value.venta?.id)
    }

    @Test fun cancelarSoloAntesDeAbrirYElPosDecideElResto() {
        val c = ctl(); c.entrarYVender()
        c.cancelar(); c.paso()
        assertEquals("CANCELADA", c.estado.value.venta?.estado)
        // ya despachando: la app ni lo intenta
        val d = ctl(); pos.venta = Venta("v1", 1, "DESPACHANDO"); d.entrarYVender()
        d.cancelar(); d.paso(); assertEquals("DESPACHANDO", d.estado.value.venta?.estado)
    }

    @Test fun cancelarConElPosRechazandoMuestraElMotivo() {
        pos.cancelErr = ErrorPos(409, "en uso")
        val c = ctl(); c.entrarYVender(); c.cancelar(); c.paso()
        assertTrue(c.estado.value.mensaje!!.contains("Ya no se puede cancelar"))
    }

    @Test fun fallaLaImpresoraYLaVentaQuedaCerradaConReintento() {
        imp.st = EstadoImpresora.SIN_PAPEL
        val c = ctl(); c.entrarYVender()
        pos.venta = pos.venta.copy(estado = "COLGADA", monto = 500.0); ts.advanceTimeBy(150); c.paso()
        c.cobrar(); c.paso()
        assertEquals("CERRADA", c.estado.value.venta?.estado); assertEquals(Impresion.FALLO, c.estado.value.impresion)
        imp.st = EstadoImpresora.LISTA; c.imprimir(); c.paso()
        assertEquals(Impresion.IMPRESA, c.estado.value.impresion)
    }

    @Test fun unEventoDelPosActualizaAlInstanteSinEsperarElSondeo() {
        val c = Controlador(pos, ts, alm, imp, "E", { "" }, { "id${++n}" }, sondeoMs = 100_000, sondeoRespaldoMs = 100_000, reconexionMs = 1_000)
        c.entrarYVender()
        ts.runCurrent()
        pos.venta = pos.venta.copy(estado = "DESPACHANDO", monto = 80.0)
        pos.bus.tryEmit(EventoPos("venta.estado", "v1")); c.paso()
        assertEquals("DESPACHANDO", c.estado.value.venta?.estado)
    }

    @Test fun unEventoDeOtraVentaNoDispara() {
        val c = Controlador(pos, ts, alm, imp, "E", { "" }, { "id${++n}" }, sondeoMs = 100_000, sondeoRespaldoMs = 100_000)
        c.entrarYVender(); ts.runCurrent()
        pos.venta = pos.venta.copy(estado = "DESPACHANDO")
        pos.bus.tryEmit(EventoPos("venta.estado", "otra")); pos.bus.tryEmit(EventoPos("cara.estado")); c.paso()
        assertEquals("AUTORIZADA", c.estado.value.venta?.estado)
    }

    private fun Controlador.alFlujo() { iniciar(); paso(); entrar("2468"); paso(); nuevaVenta(); paso() }

    @Test fun elFlujoAvanzaPorPasosYSoloSiHayDatos() {
        val c = ctl(); c.alFlujo()
        assertEquals(1, c.estado.value.paso); assertFalse(c.estado.value.puedeAvanzar)
        c.siguiente(); assertEquals(1, c.estado.value.paso)
        c.elegirCara(1); assertEquals(2, c.estado.value.paso)
        c.elegirProducto(3); assertEquals(3, c.estado.value.paso)
        c.elegirPago("credito"); c.siguiente(); assertEquals(4, c.estado.value.paso)
        assertEquals("1000", c.estado.value.borrador.entrada); assertEquals(1000.0, c.estado.value.borrador.monto!!, 0.0)
        c.siguiente(); assertEquals(5, c.estado.value.paso)
        c.atras(); assertEquals(4, c.estado.value.paso)
    }

    @Test fun preautorizarEnElPaso5EnviaPagoYMontoElegidos() {
        val c = ctl(); c.alFlujo()
        c.elegirCara(1); c.elegirProducto(3); c.elegirPago("credito"); c.siguiente(); c.fijarEntrada("2000"); c.siguiente()
        c.siguiente(); c.paso()
        assertEquals(Pantalla.SEGUIMIENTO, c.estado.value.pantalla); assertEquals(1, pos.idsRecibidos.size)
    }

    @Test fun enGalonesElMontoEsGalonesPorElPrecioDeLista() {
        val c = ctl(); c.alFlujo(); c.elegirCara(1); c.elegirProducto(3)
        c.cambiarModo(Modo.GALONES)
        assertEquals("10", c.estado.value.borrador.entrada); assertEquals(2685.0, c.estado.value.borrador.monto!!, 0.001)
        c.fijarEntrada("3.5"); assertEquals(939.75, c.estado.value.borrador.monto!!, 0.001)
        c.cambiarModo(Modo.PESOS); assertEquals(1000.0, c.estado.value.borrador.monto!!, 0.0)
    }

    @Test fun elTecladoEditaElMontoYLimitaA6Caracteres() {
        val c = ctl(); c.alFlujo(); c.elegirCara(1); c.elegirProducto(3); c.siguiente()
        c.fijarEntrada(""); assertNull(c.estado.value.borrador.monto)
        c.teclear("5"); c.teclear("00"); assertEquals("500", c.estado.value.borrador.entrada); assertEquals(500.0, c.estado.value.borrador.monto!!, 0.0)
        c.teclear("⌫"); assertEquals("50", c.estado.value.borrador.entrada)
        repeat(8) { c.teclear("9") }; assertTrue(c.estado.value.borrador.entrada.length <= 6)
        c.fijarEntrada("0"); assertNull(c.estado.value.borrador.monto); assertFalse(c.estado.value.puedeAvanzar)
    }

    @Test fun consultarPreciosMuestraLaListaDelPos() {
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso()
        c.verPrecios(); c.paso()
        assertEquals(Pantalla.PRECIOS, c.estado.value.pantalla); assertEquals(2, c.estado.value.precios.size)
    }

    @Test fun reimprimirLaUltimaImprimeUnaCopiaMarcada() {
        pos.ultima = Venta("v0", 2, "CERRADA", "efectivo", 1000.0, 3.724, 268.5, producto = 3, creada = "2026-12-04T14:30:00Z")
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso()
        c.verReimpresion(); c.paso()
        assertEquals(Pantalla.REIMPRESION, c.estado.value.pantalla)
        c.reimprimirUltima(); c.paso()
        val txt = imp.impresos.single().joinToString("\n")
        assertTrue(txt, txt.contains("REIMPRESIÓN")); assertTrue(txt.contains("Regular")); assertTrue(txt.contains("04/12/2026 10:30"))
        assertEquals(Impresion.IMPRESA, c.estado.value.impresion)
    }

    @Test fun sinImpresoraLaReimpresionAvisaYNoRompe() {
        imp.st = EstadoImpresora.NO_DISPONIBLE; pos.ultima = Venta("v0", 2, "CERRADA", monto = 1.0)
        val c = ctl(); c.iniciar(); c.paso(); c.entrar("2468"); c.paso(); c.verReimpresion(); c.reimprimirUltima(); c.paso()
        assertEquals(Impresion.FALLO, c.estado.value.impresion); assertNotNull(c.estado.value.mensaje)
    }

    @Test fun laHoraSeMuestraEnHoraLocalDeLaEstacion() {
        assertEquals("10:30", Formato.hora("2026-12-04T14:30:00Z"))
        assertEquals("04/12/2026 10:30", Formato.fechaHora("2026-12-04T10:30:00.123-04:00"))
        assertEquals("", Formato.hora("no es fecha"))
    }
}
