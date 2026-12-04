package com.estacion.terminal

import com.estacion.terminal.printing.*
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class H10PrinterTest {
    private class Falsa : SesionImpresion {
        val enviado = mutableListOf<ByteArray>(); var cerrada = 0
        override fun enviar(bytes: ByteArray) { enviado += bytes }
        override fun cerrar() { cerrada++ }
    }

    @Test fun imprimeEscPosSinCorteYCierraLaSesion() = runBlocking {
        val f = Falsa()
        H10Printer { f }.imprimir(listOf("Hola", "ñandú"))
        assertEquals(1, f.enviado.size); assertEquals(1, f.cerrada)
        val b = f.enviado[0]
        assertArrayEquals(byteArrayOf(0x1B, 0x40), b.copyOfRange(0, 2))
        assertFalse("sin cortador no debe mandar GS V", b.toList().windowed(2).any { it == listOf(0x1D.toByte(), 0x56.toByte()) })
        assertTrue(b.contains(0xA4.toByte())) // ñ en CP858
    }

    @Test fun sinServicioElEstadoEsNoDisponibleEImprimirFalla() = runBlocking {
        val p = H10Printer { null }
        assertEquals(EstadoImpresora.NO_DISPONIBLE, p.estado())
        assertTrue(runCatching { p.imprimir(listOf("x")) }.isFailure)
    }

    @Test fun elEstadoListoLiberaLaSesion() = runBlocking {
        val f = Falsa()
        assertEquals(EstadoImpresora.LISTA, H10Printer { f }.estado())
        assertEquals(1, f.cerrada); assertTrue(f.enviado.isEmpty())
    }

    @Test fun siElEnvioFallaLaSesionSeCierraIgual() = runBlocking {
        val f = object : SesionImpresion { var c = 0; override fun enviar(bytes: ByteArray) = throw RuntimeException("x"); override fun cerrar() { c++ } }
        assertTrue(runCatching { H10Printer { f }.imprimir(listOf("x")) }.isFailure)
        assertEquals(1, f.c)
    }

    @Test fun elCodificadorSinCorteNoLlevaGsV() {
        assertFalse(EscPos.codificar(listOf("a"), corte = false).toList().windowed(2).any { it == listOf(0x1D.toByte(), 0x56.toByte()) })
        assertTrue(EscPos.codificar(listOf("a")).toList().windowed(2).any { it == listOf(0x1D.toByte(), 0x56.toByte()) })
    }
}
