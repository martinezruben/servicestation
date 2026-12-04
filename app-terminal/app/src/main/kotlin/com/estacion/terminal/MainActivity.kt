package com.estacion.terminal

import android.content.Context
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.activity.compose.setContent
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.setValue
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey
import com.estacion.terminal.data.PosApi
import com.estacion.terminal.data.Registro
import com.estacion.terminal.domain.Almacen
import com.estacion.terminal.domain.Controlador
import com.estacion.terminal.printing.Impresoras
import com.estacion.terminal.ui.PantallaConfigurar
import com.estacion.terminal.ui.PantallaTerminal
import com.estacion.terminal.ui.TemaTerminal
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/** URL del POS y clave de la terminal: se guardan cifradas (Keystore). Nunca van a logs. */
class Config(ctx: Context) {
    private val p = EncryptedSharedPreferences.create(
        ctx, "terminal", MasterKey.Builder(ctx).setKeyScheme(MasterKey.KeyScheme.AES256_GCM).build(),
        EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV, EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
    )
    var url: String? get() = p.getString("url", null); set(v) = p.edit().putString("url", v).apply()
    var clave: String? get() = p.getString("clave", null); set(v) = p.edit().putString("clave", v).apply()
    var estacion: String get() = p.getString("estacion", "ESTACION")!!; set(v) = p.edit().putString("estacion", v).apply()
    val almacen = object : Almacen {
        override var ventaEnCurso: String? get() = p.getString("venta", null); set(v) = p.edit().putString("venta", v).apply()
    }
}

class MainActivity : ComponentActivity() {
    /**
     * Modo quiosco (§3): pantalla completa inmersiva y lock task. Con el equipo como Device Owner (MDM) el bloqueo es
     * silencioso; sin él Android pide fijar la pantalla (screen pinning) y el operario aún puede salir con un gesto.
     */
    private fun entrarEnQuiosco() {
        WindowCompat.setDecorFitsSystemWindows(window, false)
        WindowInsetsControllerCompat(window, window.decorView).apply {
            systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            hide(WindowInsetsCompat.Type.systemBars())
        }
        try { startLockTask() } catch (_: Exception) { /* sin permiso de lock task: se sigue en pantalla completa */ }
    }

    override fun onResume() { super.onResume(); entrarEnQuiosco() }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.setFlags(WindowManager.LayoutParams.FLAG_SECURE, WindowManager.LayoutParams.FLAG_SECURE) // sin capturas con el PIN
        val config = Config(this)
        val dispositivo = Identificador.de(this)
        setContent {
            TemaTerminal {
                var listo by remember { mutableStateOf(config.url != null && config.clave != null) }
                if (!listo) {
                    PantallaConfigurar(config.url.orEmpty(), dispositivo, { url, codigo -> Registro.registrar(url, dispositivo, codigo) }) { url, clave, estacion ->
                        config.url = url; config.clave = clave; config.estacion = estacion; listo = true
                    }
                } else {
                    val scope = rememberCoroutineScope()
                    val ctl = remember {
                        Controlador(
                            PosApi(config.url!!, config.clave!!), scope, config.almacen, Impresoras.paraDispositivo(applicationContext, android.os.Build.MANUFACTURER, android.os.Build.MODEL),
                            config.estacion, ahora = { SimpleDateFormat("dd/MM/yyyy HH:mm", Locale.US).format(Date()) },
                        )
                    }
                    val estado by ctl.estado.collectAsState()
                    LaunchedEffect(Unit) { ctl.iniciar() }
                    PantallaTerminal(estado, ctl) { config.url = null; config.clave = null; listo = false }
                }
            }
        }
    }
}
