package com.estacion.terminal

import com.estacion.terminal.data.Venta
import com.estacion.terminal.printing.EscPos
import com.estacion.terminal.printing.Recibo58
import org.junit.Assert.*
import org.junit.Test

class ImpresionTest {
    private val v = Venta("venta-0123456789", 3, "CERRADA", "efectivo", 1234.5, 4.598, 268.5)

    @Test fun elReciboNuncaPasaDe32Columnas() {
        val l = Recibo58.formatear("ESTACION DE SERVICIO MUY LARGA SANTO DOMINGO ESTE", "Pedro Antonio Martínez de la Cruz", "Gasolina Premium Super", v, "04/12/2026 10:00")
        assertTrue(l.all { it.length <= Recibo58.COLUMNAS })
    }

    @Test fun elReciboLlevaTotalVolumenYMarcaDeReimpresion() {
        val txt = Recibo58.formatear("EST", "Pedro", "Regular", v, "f", copia = true).joinToString("\n")
        assertTrue(txt.contains("1,234.50")); assertTrue(txt.contains("4.598")); assertTrue(txt.contains("REIMPRESIÓN")); assertTrue(txt.contains("23456789"))
    }

    @Test fun paresAlineadosALaDerecha() {
        val p = Recibo58.par("Total", "10.00"); assertEquals(32, p.length); assertTrue(p.endsWith("10.00")); assertTrue(p.startsWith("Total"))
    }

    @Test fun escPosInicializaImprimeYCorta() {
        val b = EscPos.codificar(listOf("Ñandú"))
        assertArrayEquals(byteArrayOf(0x1B, 0x40), b.copyOfRange(0, 2))
        assertArrayEquals(byteArrayOf(0x1D, 0x56, 0x42, 0x00), b.copyOfRange(b.size - 4, b.size))
        assertTrue("Ñ en CP858 es 0xA5", b.contains(0xA5.toByte()))
    }
}
