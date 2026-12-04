package com.estacion.terminal

import android.annotation.SuppressLint
import android.content.Context
import android.os.Build
import android.provider.Settings

/**
 * Identificador de esta terminal para darla de alta en el BOS y registrarla en el POS: el serial si Android lo deja leer
 * (Android 10+ lo exige privilegiado: equipos con el SDK del fabricante o Device Owner) y, si no, ANDROID_ID.
 * El prefijo dice cuál es; se muestra en pantalla para que el administrador lo copie al BOS tal cual.
 */
object Identificador {
    @SuppressLint("HardwareIds", "MissingPermission")
    fun de(ctx: Context): String {
        val serial = try { Build.getSerial() } catch (_: Exception) { null }
        if (!serial.isNullOrBlank() && !serial.equals(Build.UNKNOWN, ignoreCase = true)) return "serial:$serial"
        val id = Settings.Secure.getString(ctx.contentResolver, Settings.Secure.ANDROID_ID).orEmpty()
        return "android:$id"
    }
}
