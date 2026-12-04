package com.estacion.terminal.printing

import com.estacion.terminal.data.Venta
import java.io.OutputStream
import java.nio.charset.Charset
import java.text.NumberFormat
import java.util.Locale

enum class EstadoImpresora { LISTA, SIN_PAPEL, TAPA_ABIERTA, SOBRECALENTADA, NO_DISPONIBLE }

/** Interfaz propia (docs/ARQUITECTURA_APP_TERMINAL.md §8). Un adaptador por equipo; el resto de la app no sabe cuál es. */
interface ReceiptPrinter {
    suspend fun estado(): EstadoImpresora
    suspend fun imprimir(lineas: List<String>)
}

/** Sin impresora usable: la app avisa y no cierra la venta por eso. */
object SinImpresora : ReceiptPrinter {
    override suspend fun estado() = EstadoImpresora.NO_DISPONIBLE
    override suspend fun imprimir(lineas: List<String>) = error("No hay impresora disponible")
}

/** Respaldo genérico ESC/POS sobre cualquier flujo (Bluetooth, USB, servicio del equipo). No lee estado de papel. */
class EscPosPrinter(private val salida: () -> OutputStream) : ReceiptPrinter {
    override suspend fun estado() = EstadoImpresora.LISTA
    override suspend fun imprimir(lineas: List<String>) {
        salida().use { it.write(EscPos.codificar(lineas)); it.flush() }
    }
}

object EscPos {
    private val CP858: Charset = Charset.forName("IBM00858")

    fun codificar(lineas: List<String>, corte: Boolean = true): ByteArray {
        val b = java.io.ByteArrayOutputStream()
        b.write(byteArrayOf(0x1B, 0x40))              // ESC @ : reinicia
        b.write(byteArrayOf(0x1B, 0x74, 19))          // ESC t 19 : página CP858 (acentos y ñ)
        lineas.forEach { b.write((it + "\n").toByteArray(CP858)) }
        b.write(byteArrayOf(0x0A, 0x0A, 0x0A))        // avance de papel
        if (corte) b.write(byteArrayOf(0x1D, 0x56, 0x42, 0x00))  // GS V B 0 : corte parcial (las integradas no tienen cortador)
        return b.toByteArray()
    }
}

/**
 * Comprobante interno de la venta a 32 columnas (58 mm). NO es el e-CF: el POS aún no emite e-CF ni enviará
 * el contenido fiscal (el QR y el código de seguridad llegarán con la fase de DGII).
 */
object Recibo58 {
    const val COLUMNAS = 32
    private val dinero = NumberFormat.getNumberInstance(Locale.US).apply { minimumFractionDigits = 2; maximumFractionDigits = 2 }
    private val volumen = NumberFormat.getNumberInstance(Locale.US).apply { minimumFractionDigits = 3; maximumFractionDigits = 3 }

    fun centrar(t: String) = t.take(COLUMNAS).let { " ".repeat((COLUMNAS - it.length) / 2) + it }
    fun par(izq: String, der: String): String {
        val r = der.take(COLUMNAS)
        val l = izq.take((COLUMNAS - r.length - 1).coerceAtLeast(0))
        return l + " ".repeat(COLUMNAS - l.length - r.length) + r
    }

    fun formatear(estacion: String, operador: String, producto: String, v: Venta, fecha: String, copia: Boolean = false): List<String> = buildList {
        add(centrar(estacion))
        add(centrar("COMPROBANTE DE VENTA"))
        if (copia) add(centrar("*** REIMPRESIÓN ***"))
        add("-".repeat(COLUMNAS))
        add(par("Fecha", fecha))
        add(par("Cara", v.cara.toString()))
        add(par("Producto", producto))
        add(par("Volumen (gal)", volumen.format(v.volumen)))
        add(par("Precio", dinero.format(v.precio)))
        add(par("Pago", v.formaPago))
        add("-".repeat(COLUMNAS))
        add(par("TOTAL RD$", dinero.format(v.monto)))
        add("-".repeat(COLUMNAS))
        add(par("Atendió", operador))
        add(par("Venta", v.id.takeLast(8)))
        add(centrar("Gracias por su compra"))
    }
}

/**
 * Elige el adaptador por equipo (§8). H10 (Senraise): se detecta por el servicio de impresión instalado (`H10Printer`).
 * PENDIENTE: SunmiPrinter (necesita el equipo); mientras tanto devuelve SinImpresora y la app avisa sin cerrar la venta.
 */
object Impresoras {
    fun paraDispositivo(contexto: android.content.Context, fabricante: String, modelo: String): ReceiptPrinter =
        if (H10Printer.instalado(contexto)) H10Printer(ServicioSenraise(contexto.applicationContext)) else SinImpresora
}
