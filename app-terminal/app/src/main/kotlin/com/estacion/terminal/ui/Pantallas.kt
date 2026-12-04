package com.estacion.terminal.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.estacion.terminal.data.Estados
import com.estacion.terminal.domain.Borrador
import com.estacion.terminal.domain.Controlador
import com.estacion.terminal.domain.Estado
import com.estacion.terminal.domain.Impresion
import com.estacion.terminal.domain.Pantalla
import java.text.NumberFormat
import java.util.Locale

private val Oscuro: ColorScheme = darkColorScheme(
    primary = Color(0xFF4FC3F7), onPrimary = Color(0xFF00212E), background = Color(0xFF0E1620), surface = Color(0xFF16222F),
    onBackground = Color(0xFFEAF2F8), onSurface = Color(0xFFEAF2F8), error = Color(0xFFFF8A80),
)
private val OK = Color(0xFF69DB7C)
private val AVISO = Color(0xFFFFD166)

@Composable
fun TemaTerminal(contenido: @Composable () -> Unit) {
    MaterialTheme(colorScheme = Oscuro) { Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) { contenido() } }
}

private fun dinero(n: Double) = "RD$ " + NumberFormat.getNumberInstance(Locale.US).apply { minimumFractionDigits = 2; maximumFractionDigits = 2 }.format(n)
private fun vol(n: Double) = NumberFormat.getNumberInstance(Locale.US).apply { minimumFractionDigits = 3; maximumFractionDigits = 3 }.format(n) + " gal"

/** Botón grande (≥ 56 dp: guantes y sol). */
@Composable
private fun Grande(texto: String, modifier: Modifier = Modifier, principal: Boolean = true, activo: Boolean = true, onClick: () -> Unit) {
    val m = modifier.fillMaxWidth().heightIn(min = 56.dp)
    if (principal) Button(onClick, m, enabled = activo) { Text(texto, fontSize = 18.sp, fontWeight = FontWeight.Bold) }
    else OutlinedButton(onClick, m, enabled = activo) { Text(texto, fontSize = 17.sp) }
}

@Composable
private fun Mensaje(texto: String?) {
    if (texto != null) Text("⚠ $texto", color = AVISO, fontSize = 16.sp, modifier = Modifier.padding(vertical = 8.dp))
}

@Composable
private fun Titulo(texto: String) = Text(texto, fontSize = 26.sp, fontWeight = FontWeight.ExtraBold, modifier = Modifier.padding(bottom = 12.dp))

@Composable
fun PantallaConfigurar(urlInicial: String, guardar: (String, String, String) -> Unit) {
    var url by remember { mutableStateOf(urlInicial.ifEmpty { "http://192.168.1.10:8080" }) }
    var clave by remember { mutableStateOf("") }
    var estacion by remember { mutableStateOf("") }
    Column(Modifier.padding(20.dp).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Configurar terminal")
        Text("Dirección del POS y clave de esta terminal (pos admin nueva-terminal -tipo pista).")
        OutlinedTextField(url, { url = it }, label = { Text("Dirección del POS") }, singleLine = true, modifier = Modifier.fillMaxWidth())
        OutlinedTextField(clave, { clave = it }, label = { Text("Clave de la terminal") }, singleLine = true, visualTransformation = PasswordVisualTransformation(), modifier = Modifier.fillMaxWidth())
        OutlinedTextField(estacion, { estacion = it }, label = { Text("Nombre en el comprobante") }, singleLine = true, modifier = Modifier.fillMaxWidth())
        Grande("Guardar", activo = url.isNotBlank() && clave.isNotBlank()) { guardar(url.trim(), clave.trim(), estacion.trim().ifEmpty { "ESTACION" }) }
    }
}

@Composable
fun PantallaTerminal(e: Estado, c: Controlador, reconfigurar: () -> Unit) {
    Box(Modifier.fillMaxSize().padding(16.dp)) {
        when (e.pantalla) {
            Pantalla.SIN_CONEXION -> SinConexion(e, c, reconfigurar)
            Pantalla.PIN -> Pin(e, "Ingrese su PIN", "Entrar") { c.entrar(it) }
            Pantalla.CAMBIO_PIN -> CambioPin(e, c)
            Pantalla.INICIO -> Inicio(e, c)
            Pantalla.NUEVA_VENTA -> NuevaVenta(e, c)
            Pantalla.SEGUIMIENTO -> Seguimiento(e, c)
        }
    }
}

@Composable
private fun SinConexion(e: Estado, c: Controlador, reconfigurar: () -> Unit) {
    Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
        Titulo("Sin conexión")
        Text("No se puede hablar con el POS. No se pueden iniciar ventas.", fontSize = 17.sp)
        Mensaje(e.mensaje)
        Grande("Reintentar", Modifier.padding(top = 16.dp), activo = !e.ocupado) { c.iniciar() }
        Grande("Cambiar dirección del POS", Modifier.padding(top = 8.dp), principal = false) { reconfigurar() }
    }
}

@Composable
private fun Pin(e: Estado, titulo: String, boton: String, enviar: (String) -> Unit) {
    var pin by remember { mutableStateOf("") }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo(titulo)
        Text("•".repeat(pin.length).ifEmpty { " " }, fontSize = 40.sp, letterSpacing = 8.sp)
        Mensaje(e.mensaje)
        listOf("123", "456", "789", "⌫0✓").forEach { fila ->
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                fila.forEach { t ->
                    Grande(t.toString(), Modifier.weight(1f), principal = t == '✓', activo = !e.ocupado) {
                        when (t) {
                            '⌫' -> pin = pin.dropLast(1)
                            '✓' -> if (pin.length >= 4) enviar(pin)
                            else -> if (pin.length < 6) pin += t
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun CambioPin(e: Estado, c: Controlador) {
    var actual by remember { mutableStateOf("") }
    var nuevo by remember { mutableStateOf("") }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Cambie su PIN")
        Text("Su PIN es temporal. Elija uno nuevo de 4 a 6 dígitos.")
        OutlinedTextField(actual, { actual = it.filter(Char::isDigit).take(6) }, label = { Text("PIN actual") }, singleLine = true,
            keyboardOptions = androidx.compose.foundation.text.KeyboardOptions(keyboardType = KeyboardType.NumberPassword), visualTransformation = PasswordVisualTransformation(), modifier = Modifier.fillMaxWidth())
        OutlinedTextField(nuevo, { nuevo = it.filter(Char::isDigit).take(6) }, label = { Text("PIN nuevo") }, singleLine = true,
            keyboardOptions = androidx.compose.foundation.text.KeyboardOptions(keyboardType = KeyboardType.NumberPassword), visualTransformation = PasswordVisualTransformation(), modifier = Modifier.fillMaxWidth())
        Mensaje(e.mensaje)
        Grande("Cambiar PIN", activo = !e.ocupado && actual.length >= 4 && nuevo.length >= 4) { c.cambiarPin(actual, nuevo) }
    }
}

@Composable
private fun Inicio(e: Estado, c: Controlador) {
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Hola, ${e.sesion?.usuario?.nombre.orEmpty()}")
        if (!e.fusionConectado) Text("⚠ El POS no tiene conexión con los surtidores: no se pueden iniciar ventas.", color = AVISO, fontSize = 16.sp)
        Mensaje(e.mensaje)
        Grande("Nueva venta", activo = e.puedeVender && !e.ocupado) { c.nuevaVenta() }
        Text("Última venta", fontSize = 18.sp, fontWeight = FontWeight.Bold, modifier = Modifier.padding(top = 8.dp))
        val u = e.ultima
        if (u == null) Text("Todavía no hay ventas.") else {
            Text("Cara ${u.cara} · ${Estados.texto(u.estado)}", fontSize = 17.sp)
            Text("${dinero(u.monto)} · ${vol(u.volumen)} · ${u.formaPago}", fontSize = 17.sp)
        }
        Grande("Salir", Modifier.padding(top = 16.dp), principal = false) { c.salir() }
    }
}

@Composable
private fun NuevaVenta(e: Estado, c: Controlador) {
    val b = e.borrador
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Titulo("Nueva venta")
        Mensaje(e.mensaje)
        Text("1. Surtidor", fontWeight = FontWeight.Bold, fontSize = 18.sp)
        fila(e.caras.map { it.cara to (if (it.disponible) "Cara ${it.cara}" else "Cara ${it.cara} ✕") }, b.cara, { id -> e.caras.firstOrNull { it.cara == id }?.disponible == true }) { id -> c.editar { it.copy(cara = id) } }
        Text("2. Combustible", fontWeight = FontWeight.Bold, fontSize = 18.sp)
        fila(e.precios.map { it.producto to "${it.nombre}\n${dinero(it.precio)}" }, b.producto, { true }) { id -> c.editar { it.copy(producto = id) } }
        Text("3. Pago", fontWeight = FontWeight.Bold, fontSize = 18.sp)
        fila(listOf("efectivo", "tarjeta", "credito", "flota").mapIndexed { i, p -> i to p.replaceFirstChar { it.uppercase() } }, listOf("efectivo", "tarjeta", "credito", "flota").indexOf(b.pago), { true }) { i ->
            c.editar { it.copy(pago = listOf("efectivo", "tarjeta", "credito", "flota")[i]) }
        }
        Text("4. Monto", fontWeight = FontWeight.Bold, fontSize = 18.sp)
        fila(listOf(500, 1000, 2000, 3000).map { it to dinero(it.toDouble()).removeSuffix(".00") }, b.monto?.toInt(), { true }) { m -> c.editar { it.copy(monto = m.toDouble()) } }
        var otro by remember { mutableStateOf("") }
        OutlinedTextField(otro, { t -> otro = t.filter { ch -> ch.isDigit() || ch == '.' }.take(9); c.editar { it.copy(monto = otro.toDoubleOrNull()) } },
            label = { Text("Otro monto (RD$)") }, singleLine = true, modifier = Modifier.fillMaxWidth(),
            keyboardOptions = androidx.compose.foundation.text.KeyboardOptions(keyboardType = KeyboardType.Decimal))
        Grande("Confirmar ${b.monto?.let { dinero(it) } ?: ""}".trim(), activo = b.completo && !e.ocupado) { c.confirmar() }
        Grande("Volver", principal = false) { c.volverInicio() }
    }
}

@Composable
private fun <T> fila(items: List<Pair<T, String>>, elegido: T?, habilitado: (T) -> Boolean, alElegir: (T) -> Unit) {
    items.chunked(2).forEach { par ->
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
            par.forEach { (id, texto) ->
                val sel = id == elegido
                if (sel) Button({ alElegir(id) }, Modifier.weight(1f).heightIn(min = 56.dp), enabled = habilitado(id)) { Text("✓ $texto", fontSize = 16.sp) }
                else OutlinedButton({ alElegir(id) }, Modifier.weight(1f).heightIn(min = 56.dp), enabled = habilitado(id), border = BorderStroke(1.dp, MaterialTheme.colorScheme.primary)) { Text(texto, fontSize = 16.sp) }
            }
            if (par.size == 1) Box(Modifier.weight(1f))
        }
    }
}

@Composable
private fun Seguimiento(e: Estado, c: Controlador) {
    val v = e.venta ?: return
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Cara ${v.cara}")
        Text(Estados.texto(v.estado), fontSize = 24.sp, fontWeight = FontWeight.Bold, color = if (v.estado == "CERRADA") OK else MaterialTheme.colorScheme.primary)
        if (e.reconectando) Text("↻ Reconectando… El despacho no se afecta.", color = AVISO, fontSize = 16.sp)
        Text(dinero(v.monto), fontSize = 40.sp, fontWeight = FontWeight.ExtraBold)
        Text("${vol(v.volumen)} · ${dinero(v.precio)}/gal · ${v.formaPago}", fontSize = 17.sp)
        v.anomalia?.let { Text("⚠ $it", color = AVISO) }
        Mensaje(e.mensaje)
        if (v.estado == Estados.COLGADA && e.puedeCobrar) Grande("Cobrar ${dinero(v.monto)}", activo = !e.ocupado) { c.cobrar() }
        if (Estados.cancelable(v.estado)) Grande("Cancelar venta", principal = false, activo = !e.ocupado) { c.cancelar() }
        if (v.estado == "CERRADA") {
            Text(
                when (e.impresion) {
                    Impresion.IMPRIMIENDO -> "Imprimiendo…"; Impresion.IMPRESA -> "✓ Comprobante impreso"
                    Impresion.FALLO -> "✕ No se pudo imprimir. La venta está cerrada."; Impresion.NINGUNA -> ""
                },
                fontSize = 17.sp,
            )
            if (e.impresion == Impresion.FALLO) Grande("Reintentar impresión", principal = false) { c.imprimir() }
        }
        if (v.terminada) Grande("Terminar") { c.volverInicio() }
    }
}
