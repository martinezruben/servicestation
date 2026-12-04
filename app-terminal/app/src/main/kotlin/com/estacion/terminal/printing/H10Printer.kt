package com.estacion.terminal.printing

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.os.IBinder
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import recieptservice.com.recieptservice.PrinterInterface
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/** Conexión abierta con el servicio de impresión del equipo; `cerrar()` la libera. */
interface SesionImpresion {
    fun enviar(bytes: ByteArray)
    fun cerrar()
}

/** Quien abre la sesión (el servicio de Senraise en el equipo; un falso en las pruebas). null = no disponible. */
fun interface AbreSesion { fun abrir(): SesionImpresion? }

/**
 * H10 y similares (Senraise): ESC/POS por el servicio de impresión del fabricante (`printEpson`).
 * SIN PROBAR en un H10 real: el patrón sale de coupons_android, que ya imprime ahí. Sin cortador: avanza papel y no manda corte.
 * No lee papel ni tapa (el servicio no lo expone en esta interfaz): `estado()` solo dice si el servicio responde.
 */
class H10Printer(private val sesion: AbreSesion) : ReceiptPrinter {
    override suspend fun estado(): EstadoImpresora = withContext(Dispatchers.IO) {
        val s = try { sesion.abrir() } catch (_: Exception) { null }
        if (s == null) EstadoImpresora.NO_DISPONIBLE else { s.cerrar(); EstadoImpresora.LISTA }
    }

    override suspend fun imprimir(lineas: List<String>) = withContext(Dispatchers.IO) {
        val s = sesion.abrir() ?: error("El servicio de impresión del H10 no responde")
        try { s.enviar(EscPos.codificar(lineas, corte = false)) } finally { s.cerrar() }
    }

    companion object {
        const val PAQUETE = "recieptservice.com.recieptservice"
        const val SERVICIO = "recieptservice.com.recieptservice.service.PrinterService"

        fun instalado(c: Context): Boolean = try { c.packageManager.getPackageInfo(PAQUETE, 0); true } catch (_: Exception) { false }
    }
}

/** Abre el servicio de Senraise: se arranca y se enlaza (como en su SDK) y se espera hasta 3 s. */
class ServicioSenraise(private val contexto: Context) : AbreSesion {
    override fun abrir(): SesionImpresion? {
        val espera = CountDownLatch(1)
        var servicio: PrinterInterface? = null
        val enlace = object : ServiceConnection {
            override fun onServiceConnected(n: ComponentName, b: IBinder) { servicio = PrinterInterface.Stub.asInterface(b); espera.countDown() }
            override fun onServiceDisconnected(n: ComponentName) { servicio = null }
        }
        val intent = Intent().setClassName(H10Printer.PAQUETE, H10Printer.SERVICIO)
        val enlazado = try { contexto.startService(intent); contexto.bindService(intent, enlace, Context.BIND_AUTO_CREATE) } catch (_: Exception) { false }
        if (!enlazado || !espera.await(3, TimeUnit.SECONDS)) {
            try { contexto.unbindService(enlace) } catch (_: Exception) { }
            return null
        }
        val s = servicio ?: return null
        return object : SesionImpresion {
            override fun enviar(bytes: ByteArray) = s.printEpson(bytes)
            override fun cerrar() { try { contexto.unbindService(enlace) } catch (_: Exception) { } }
        }
    }
}
