package com.estacion.terminal.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import kotlinx.coroutines.launch
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.estacion.terminal.data.Estados
import com.estacion.terminal.domain.Controlador
import com.estacion.terminal.domain.Estado
import com.estacion.terminal.domain.Formato
import com.estacion.terminal.domain.Impresion
import com.estacion.terminal.domain.Modo
import com.estacion.terminal.domain.Pantalla
import com.estacion.terminal.domain.PestanaReimpresion
import com.estacion.terminal.printing.Recibo58
import java.text.NumberFormat
import java.util.Locale

internal fun dinero(n: Double) = "RD$ " + NumberFormat.getNumberInstance(Locale.US).apply { minimumFractionDigits = 2; maximumFractionDigits = 2 }.format(n)
internal fun gal(n: Double) = String.format(Locale.US, "%.2f", n)
private fun pad2(n: Int) = n.toString().padStart(2, '0')

@Composable
fun PantallaConfigurar(
    urlInicial: String,
    dispositivo: String,
    registrar: suspend (url: String, codigo: String) -> String,
    guardar: (String, String, String) -> Unit,
) {
    var url by remember { mutableStateOf(urlInicial.ifEmpty { "http://192.168.1.10:8080" }) }
    var estacion by remember { mutableStateOf("") }
    var codigo by remember { mutableStateOf("") }
    var claveManual by remember { mutableStateOf("") }
    var conClave by remember { mutableStateOf(false) }
    var ocupado by remember { mutableStateOf(false) }
    var mensaje by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    fun intentar(c: String) {
        if (ocupado || url.isBlank()) return
        ocupado = true; mensaje = null
        scope.launch {
            try { guardar(url.trim(), registrar(url.trim(), c), estacion.trim().ifEmpty { "ESTACION" }) }
            catch (e: Exception) { mensaje = e.message ?: "No se pudo registrar"; codigo = "" }
            finally { ocupado = false }
        }
    }
    Column(Modifier.systemBarsPadding().padding(20.dp).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text("Registrar terminal", fontSize = 26.sp, fontWeight = FontWeight.ExtraBold)
        Text("La terminal debe estar dada de alta en el BOS con este ID y la IP de este equipo. En el POS pulsa «Registrar esta terminal» y escribe aquí el código de 6 dígitos.", color = Paleta.tenue(.74f))
        Vidrio(Modifier.fillMaxWidth()) {
            Text("ID DE ESTA TERMINAL", fontSize = 11.sp, fontWeight = FontWeight.Bold, color = Paleta.tenue(.64f), letterSpacing = 1.sp)
            androidx.compose.foundation.text.selection.SelectionContainer { Text(dispositivo, fontSize = 18.sp, fontWeight = FontWeight.Bold, modifier = Modifier.padding(top = 4.dp)) }
        }
        Campo(url, { url = it }, "Dirección del POS")
        Campo(estacion, { estacion = it }, "Nombre en el comprobante")
        if (!conClave) {
            Campo(codigo, { v -> codigo = v.filter(Char::isDigit).take(6); if (codigo.length == 6) intentar(codigo) }, "Código de registro (6 dígitos)", numerico = true)
        } else {
            Campo(claveManual, { claveManual = it }, "Clave de la terminal (instalación local)", clave = true)
            BotonGrande("Guardar", Modifier.fillMaxWidth(), activo = url.isNotBlank() && claveManual.isNotBlank()) { guardar(url.trim(), claveManual.trim(), estacion.trim().ifEmpty { "ESTACION" }) }
        }
        Text(mensaje.orEmpty(), fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = Paleta.Error, modifier = Modifier.heightIn(min = 18.dp))
        BotonSec(if (conClave) "Usar código de registro" else "Tengo la clave de la terminal", Modifier.fillMaxWidth(), tam = 13.sp) { conClave = !conClave; mensaje = null }
    }
}

@Composable
private fun Campo(valor: String, cambio: (String) -> Unit, etiqueta: String, clave: Boolean = false, numerico: Boolean = false) {
    OutlinedTextField(
        valor, cambio, label = { Text(etiqueta) }, singleLine = true, modifier = Modifier.fillMaxWidth().heightIn(min = 56.dp),
        visualTransformation = if (clave) PasswordVisualTransformation() else androidx.compose.ui.text.input.VisualTransformation.None,
        keyboardOptions = if (numerico) KeyboardOptions(keyboardType = KeyboardType.NumberPassword) else KeyboardOptions.Default,
        shape = RoundedCornerShape(12.dp),
    )
}

/** Estructura del diseño: cabecera, progreso de pasos (solo al preparar), contenido y barra de acción. */
@Composable
fun PantallaTerminal(e: Estado, c: Controlador, reconfigurar: () -> Unit) {
    val barra = barraDe(e, c)
    Column(Modifier.fillMaxSize().systemBarsPadding()) {
        Cabecera(e)
        if (e.pantalla == Pantalla.FLUJO) Pasos(e.paso)
        Box(Modifier.weight(1f).fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 6.dp)) {
            when (e.pantalla) {
                Pantalla.SIN_CONEXION -> SinConexion(e, c, reconfigurar)
                Pantalla.PIN -> Pin(e, c)
                Pantalla.CAMBIO_PIN -> CambioPin(e, c)
                Pantalla.INICIO -> Inicio(e, c)
                Pantalla.PRECIOS -> Precios(e)
                Pantalla.REIMPRESION -> Reimpresion(e, c)
                Pantalla.FLUJO -> when (e.paso) { 1 -> PasoSurtidor(e, c); 2 -> PasoProducto(e, c); 3 -> PasoPago(e, c); 4 -> PasoMonto(e, c); else -> PasoConfirmar(e) }
                Pantalla.SEGUIMIENTO -> Seguimiento(e)
            }
        }
        e.mensaje?.let { Aviso(it) }
        barra?.let { Barra(it) }
    }
}

@Composable
private fun Cabecera(e: Estado) {
    val (txt, col) = when {
        e.pantalla == Pantalla.SIN_CONEXION -> "Sin conexión" to Paleta.Error
        e.reconectando -> "Reconectando…" to Paleta.Aviso
        e.sesion != null && !e.fusionConectado -> "Sin surtidores" to Paleta.Aviso
        else -> "En línea" to Paleta.Ok
    }
    Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 14.dp, bottom = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
        Column(Modifier.weight(1f)) {
            Text("Terminal de pista", fontSize = 15.sp, fontWeight = FontWeight.ExtraBold)
            Text(if (e.sesion != null) "Operario: ${e.sesion.usuario.nombre} · ${e.estacion}" else "${e.estacion} · Ingresa tu PIN", fontSize = 12.sp, color = Paleta.tenue())
        }
        Row(Modifier.clip(RoundedCornerShape(50)).background(Paleta.Suave).padding(horizontal = 10.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(7.dp).clip(CircleShape).background(col))
            Text(" $txt", fontSize = 11.sp, fontWeight = FontWeight.Bold)
        }
    }
}

@Composable
private fun Pasos(paso: Int) {
    Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, bottom = 10.dp), horizontalArrangement = Arrangement.spacedBy(5.dp)) {
        listOf("Surtidor", "Producto", "Pago", "Monto", "Confirmar").forEachIndexed { i, l ->
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Box(Modifier.fillMaxWidth().height(4.dp).clip(RoundedCornerShape(2.dp)).background(if (i + 1 <= paso) Color(0xFF818CF8) else Color(0x1FFFFFFF)))
                Text(l, fontSize = 10.sp, fontWeight = FontWeight.SemiBold, color = if (i + 1 == paso) Paleta.Texto else Paleta.tenue(.55f))
            }
        }
    }
}

@Composable
private fun Aviso(texto: String) {
    Vidrio(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 4.dp), radio = 14.dp) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(8.dp).clip(CircleShape).background(Paleta.Aviso)); Text("  $texto", fontSize = 13.sp, fontWeight = FontWeight.SemiBold)
        }
    }
}

private class AccionBarra(val atras: Pair<String, () -> Unit>?, val siguiente: Triple<String, Boolean, () -> Unit>?)

@Composable
private fun Barra(b: AccionBarra) {
    Row(Modifier.fillMaxWidth().background(Color(0xBF090E1D)).padding(start = 16.dp, end = 16.dp, top = 10.dp, bottom = 14.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        b.atras?.let { (t, f) -> BotonSec(t, Modifier.weight(1f), onClick = f) }
        b.siguiente?.let { (t, ok, f) -> BotonGrande(t, Modifier.weight(2f), activo = ok, onClick = f) }
    }
}

private enum class Fase { AUTH, OPEN, DESP, PAGO, LISTO, FIN }

private fun faseDe(e: Estado): Fase {
    val v = e.venta ?: return Fase.AUTH
    return when (v.estado) {
        "CREADA", "AUTORIZANDO", "CANCELANDO" -> Fase.AUTH
        "AUTORIZADA" -> Fase.OPEN
        "ABIERTA", "DESPACHANDO" -> Fase.DESP
        "COLGADA", "COBRANDO" -> Fase.PAGO
        "CERRADA" -> if (e.impresion == Impresion.IMPRESA) Fase.LISTO else Fase.PAGO
        else -> Fase.FIN
    }
}

private fun barraDe(e: Estado, c: Controlador): AccionBarra? = when (e.pantalla) {
    Pantalla.FLUJO -> AccionBarra(
        (if (e.paso == 1) "Inicio" else "Atrás") to { c.atras() },
        Triple(if (e.paso == 5) "Preautorizar" else "Siguiente", e.puedeAvanzar && !e.ocupado) { c.siguiente() },
    )
    Pantalla.PRECIOS, Pantalla.REIMPRESION -> AccionBarra("‹ Inicio" to { c.volverInicio() }, null)
    Pantalla.SEGUIMIENTO -> when (faseDe(e)) {
        Fase.AUTH, Fase.OPEN -> AccionBarra(if (Estados.cancelable(e.venta?.estado.orEmpty()) && !e.ocupado) "Cancelar preautorización" to { c.cancelar() } else null, null)
        Fase.DESP -> null
        Fase.PAGO -> when {
            e.venta?.estado == Estados.COLGADA && e.puedeCobrar -> AccionBarra(null, Triple("Cobrar ${dinero(e.venta.monto)}", !e.ocupado) { c.cobrar() })
            e.venta?.estado == "CERRADA" && e.impresion == Impresion.FALLO -> AccionBarra("Terminar" to { c.volverInicio() }, Triple("Reintentar impresión", true) { c.imprimir() })
            else -> null
        }
        Fase.LISTO -> AccionBarra("Reimprimir" to { c.verReimpresion(laActual = true) }, Triple("Listo", true) { c.volverInicio() })
        Fase.FIN -> AccionBarra(null, Triple("Listo", true) { c.volverInicio() })
    }
    else -> null
}

@Composable
private fun SinConexion(e: Estado, c: Controlador, reconfigurar: () -> Unit) {
    Column(Modifier.fillMaxWidth().padding(top = 80.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Text("Sin conexión", fontSize = 26.sp, fontWeight = FontWeight.ExtraBold)
        Text("No se puede hablar con el POS. No se pueden iniciar ventas; se reintenta al tocar.", color = Paleta.tenue(.78f), textAlign = TextAlign.Center)
        BotonGrande("Reintentar", Modifier.fillMaxWidth(), activo = !e.ocupado) { c.iniciar() }
        BotonSec("Cambiar dirección del POS", Modifier.fillMaxWidth(), onClick = reconfigurar)
    }
}

@Composable
private fun Pin(e: Estado, c: Controlador) {
    var pin by remember { mutableStateOf("") }
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Box(Modifier.size(60.dp).clip(RoundedCornerShape(20.dp)).background(androidx.compose.ui.graphics.Brush.linearGradient(listOf(Paleta.Violeta, Paleta.Azul))), contentAlignment = Alignment.Center) { Text("🔒", fontSize = 26.sp) }
        Text("Ingresa tu PIN", fontSize = 26.sp, fontWeight = FontWeight.ExtraBold)
        Text("Operario de pista · 4 dígitos", fontSize = 13.sp, color = Paleta.tenue())
        Row(Modifier.padding(vertical = 4.dp).semantics { contentDescription = "${pin.length} dígitos" }, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
            repeat(4) { i -> Box(Modifier.size(18.dp).clip(CircleShape).border(2.dp, Color(0x80FFFFFF), CircleShape).background(if (i < pin.length) Paleta.Texto else Color.Transparent)) }
        }
        Text(e.mensaje.orEmpty(), fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = Paleta.Error, modifier = Modifier.heightIn(min = 18.dp))
        val teclas = listOf("1", "2", "3", "4", "5", "6", "7", "8", "9", "", "0", "⌫")
        teclas.chunked(3).forEach { fila ->
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                fila.forEach { k ->
                    if (k.isEmpty()) { Spacer(Modifier.weight(1f)); return@forEach }
                    Opcion(Modifier.weight(1f).height(64.dp), activa = !e.ocupado, onClick = {
                        if (k == "⌫") pin = pin.dropLast(1)
                        else if (pin.length < 4) { pin += k; if (pin.length == 4) { c.entrar(pin); pin = "" } }
                    }) { Text(k, fontSize = 26.sp, fontWeight = FontWeight.Bold) }
                }
            }
        }
    }
}

@Composable
private fun CambioPin(e: Estado, c: Controlador) {
    var actual by remember { mutableStateOf("") }
    var nuevo by remember { mutableStateOf("") }
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Cambia tu PIN")
        Text("Tu PIN es temporal. Elige uno nuevo de 4 dígitos que no use otro operario.", color = Paleta.tenue(.78f))
        Campo(actual, { actual = it.filter(Char::isDigit).take(4) }, "PIN actual", clave = true, numerico = true)
        Campo(nuevo, { nuevo = it.filter(Char::isDigit).take(4) }, "PIN nuevo", clave = true, numerico = true)
        BotonGrande("Cambiar PIN", Modifier.fillMaxWidth(), activo = !e.ocupado && actual.length == 4 && nuevo.length == 4) { c.cambiarPin(actual, nuevo) }
    }
}

@Composable
private fun Inicio(e: Estado, c: Controlador) {
    val u = e.ultima
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Column { Text("Hola, ${e.sesion?.usuario?.nombre.orEmpty()}", fontSize = 24.sp, fontWeight = FontWeight.ExtraBold); Text(if (e.puedeVender) "Toca para empezar una venta" else if (!e.fusionConectado) "El POS no tiene conexión con los surtidores" else "Tu perfil no puede vender", fontSize = 12.sp, color = Paleta.tenue(.64f)) }
        BotonGrande("Nueva venta", Modifier.fillMaxWidth(), activo = e.puedeVender && !e.ocupado, alto = 88.dp, tam = 24.sp) { c.nuevaVenta() }
        Vidrio(Modifier.fillMaxWidth()) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Text("ÚLTIMA VENTA", fontSize = 12.sp, fontWeight = FontWeight.Bold, color = Paleta.tenue(.64f), letterSpacing = 1.sp)
                Text(u?.let { Formato.hora(it.creada) }.orEmpty(), fontSize = 12.sp, color = Paleta.tenue())
            }
            if (u == null) Text("Todavía no hay ventas.", modifier = Modifier.padding(top = 6.dp)) else {
                Text(dinero(u.monto), fontSize = 32.sp, fontWeight = FontWeight.ExtraBold, modifier = Modifier.padding(top = 6.dp))
                Text("Surtidor ${pad2(u.cara)} · ${e.nombreProducto(u.producto)} · ${gal(u.volumen)} gal · ${u.formaPago}", fontSize = 13.sp, color = Paleta.tenue(.74f))
                Text(Estados.texto(u.estado), fontSize = 11.sp, color = Paleta.tenue(.58f))
            }
            Row(Modifier.fillMaxWidth().padding(top = 10.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                BotonSec("Reimprimir", Modifier.weight(1f), activo = u != null, tam = 13.sp) { c.verReimpresion() }
                BotonSec("Correo", Modifier.weight(1f), activo = u != null, tam = 13.sp) { c.verReimpresion(pestana = PestanaReimpresion.CORREO) }
                BotonSec("QR PDF", Modifier.weight(1f), activo = u != null, tam = 13.sp) { c.verReimpresion(pestana = PestanaReimpresion.QR) }
            }
        }
        BotonSec("Consultar precios", Modifier.fillMaxWidth(), alto = 60.dp, tam = 16.sp) { c.verPrecios() }
        if (e.precios.isNotEmpty()) Text(e.precios.take(3).joinToString(" · ") { "${it.nombre.take(4)}. ${String.format(Locale.US, "%.2f", it.precio)}" }, fontSize = 11.sp, color = Paleta.tenue(), modifier = Modifier.padding(horizontal = 4.dp))
        BotonSec("Cerrar sesión", Modifier.fillMaxWidth(), alto = 48.dp, tam = 14.sp) { c.salir() }
    }
}

@Composable
private fun Precios(e: Estado) {
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Precios actuales")
        if (e.precios.isEmpty()) Text("El POS no tiene precios cargados.", color = Paleta.tenue(.78f))
        e.precios.forEachIndexed { i, p ->
            Vidrio(Modifier.fillMaxWidth(), radio = 18.dp) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                    Box(Modifier.size(16.dp).clip(CircleShape).background(Paleta.Combustibles[i % Paleta.Combustibles.size]))
                    Column(Modifier.weight(1f)) { Text(p.nombre, fontSize = 20.sp, fontWeight = FontWeight.ExtraBold); Text("Producto ${p.producto}", fontSize = 12.sp, color = Paleta.tenue(.64f)) }
                    Text(String.format(Locale.US, "%.2f", p.precio), fontSize = 24.sp, fontWeight = FontWeight.ExtraBold); Text("/gal", fontSize = 12.sp, color = Paleta.tenue(.6f))
                }
            }
        }
        e.precios.firstOrNull()?.actualizado?.takeIf { it.isNotEmpty() }?.let {
            Box(Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(Color(0x1A34D399)).border(1.dp, Color(0x4D34D399), RoundedCornerShape(14.dp)).padding(12.dp)) {
                Text("Precios del POS, actualizados ${Formato.fechaHora(it)}. Si cambian, se reflejan solos.", fontSize = 12.sp)
            }
        }
    }
}

@Composable
private fun Reimpresion(e: Estado, c: Controlador) {
    val u = e.ultima
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Reimpresión")
        if (u == null) { Text("No hay venta para reimprimir."); return }
        Vidrio(Modifier.fillMaxWidth(), radio = 18.dp) {
            Text(dinero(u.monto), fontSize = 24.sp, fontWeight = FontWeight.ExtraBold)
            Text("${Formato.hora(u.creada)} · Surtidor ${pad2(u.cara)} · ${e.nombreProducto(u.producto)} ${gal(u.volumen)} gal · ${u.formaPago}", fontSize = 12.sp, color = Paleta.tenue(.72f))
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            listOf(PestanaReimpresion.IMPRIMIR to "Imprimir", PestanaReimpresion.CORREO to "Correo", PestanaReimpresion.QR to "QR PDF").forEach { (p, t) ->
                Opcion(Modifier.weight(1f).height(56.dp), seleccionada = e.pestana == p, onClick = { c.elegirPestana(p) }) { Text(t, fontSize = 13.sp, fontWeight = FontWeight.Bold) }
            }
        }
        when (e.pestana) {
            PestanaReimpresion.IMPRIMIR -> Vidrio(Modifier.fillMaxWidth(), radio = 16.dp) {
                Text("Se imprime una copia marcada como reimpresión.", fontSize = 13.sp, color = Paleta.tenue(.74f))
                BotonGrande("Imprimir copia", Modifier.fillMaxWidth().padding(top = 8.dp), activo = e.impresion != Impresion.IMPRIMIENDO) { c.reimprimirUltima() }
            }
            PestanaReimpresion.CORREO, PestanaReimpresion.QR -> Vidrio(Modifier.fillMaxWidth(), radio = 16.dp) {
                Text(if (e.pestana == PestanaReimpresion.CORREO) "Envío por correo (PDF)" else "QR de descarga del PDF", fontWeight = FontWeight.Bold)
                Text("Pendiente: el POS aún no emite el e-CF ni el PDF, y no tiene el endpoint de reimpresión (POST /v1/ventas/{id}/reimpresion).", fontSize = 13.sp, color = Paleta.Aviso, modifier = Modifier.padding(top = 6.dp))
            }
        }
    }
}

@Composable
private fun PasoSurtidor(e: Estado, c: Controlador) {
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("¿Qué surtidor?")
        if (e.caras.isEmpty()) Text("El POS no reporta surtidores.", color = Paleta.tenue(.78f))
        e.caras.chunked(4).forEach { fila ->
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                fila.forEach { ca ->
                    Opcion(Modifier.weight(1f).height(72.dp).semantics { contentDescription = "Surtidor ${pad2(ca.cara)}" + if (!ca.disponible) ", no disponible" else "" },
                        seleccionada = e.borrador.cara == ca.cara, activa = ca.disponible, onClick = { c.elegirCara(ca.cara) }) {
                        Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(pad2(ca.cara), fontSize = 26.sp, fontWeight = FontWeight.ExtraBold)
                            Text(if (ca.disponible) "Libre" else if (ca.ocupada) "Ocupado" else "No disponible", fontSize = 10.sp, fontWeight = FontWeight.SemiBold, color = Paleta.tenue())
                        }
                    }
                }
                repeat(4 - fila.size) { Box(Modifier.weight(1f)) }
            }
        }
    }
}

@Composable
private fun PasoProducto(e: Estado, c: Controlador) {
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Producto", "Surtidor ${pad2(e.borrador.cara ?: 0)}")
        e.precios.forEachIndexed { i, p ->
            Opcion(Modifier.fillMaxWidth().heightIn(min = 84.dp), seleccionada = e.borrador.producto == p.producto, onClick = { c.elegirProducto(p.producto) }) {
                Row(Modifier.fillMaxWidth().padding(horizontal = 18.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
                    Box(Modifier.size(16.dp).clip(CircleShape).background(Paleta.Combustibles[i % Paleta.Combustibles.size]))
                    Column(Modifier.weight(1f)) { Text(p.nombre, fontSize = 20.sp, fontWeight = FontWeight.ExtraBold); Text("Producto ${p.producto}", fontSize = 12.sp, color = Paleta.tenue()) }
                    Text(String.format(Locale.US, "%.2f", p.precio) + " /gal", fontSize = 16.sp, fontWeight = FontWeight.Bold)
                }
            }
        }
    }
}

@Composable
private fun PasoPago(e: Estado, c: Controlador) {
    // Tarjeta y flota: el POS aún no cobra con terminal bancario ni flota (fases 4 y 5): se muestran, deshabilitadas.
    val metodos = listOf(
        Triple("efectivo", "Efectivo", "Cobra el operario" to true), Triple("tarjeta", "Tarjeta", "Pendiente (fase 4)" to false),
        Triple("credito", "Crédito", "Cuenta de cliente" to true), Triple("flota", "Flota", "Pendiente (fase 5)" to false),
    )
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Forma de pago")
        metodos.chunked(2).forEach { par ->
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                par.forEach { (id, nombre, d) ->
                    Opcion(Modifier.weight(1f).height(92.dp), seleccionada = e.borrador.pago == id, activa = d.second, onClick = { c.elegirPago(id) }) {
                        Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                            Text(nombre, fontSize = 18.sp, fontWeight = FontWeight.ExtraBold); Text(d.first, fontSize = 11.5.sp, color = Paleta.tenue())
                        }
                    }
                }
            }
        }
        Opcion(Modifier.fillMaxWidth().heightIn(min = 56.dp), activa = false, onClick = {}) {
            Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp)) {
                Text("Comprobante con RNC", fontSize = 15.sp); Text("Pendiente: crédito fiscal (E31) llega con el e-CF. Hoy sale de consumo (E32).", fontSize = 11.5.sp, color = Paleta.tenue(.62f))
            }
        }
    }
}

@Composable
private fun PasoMonto(e: Estado, c: Controlador) {
    val b = e.borrador
    val n = b.entrada.toDoubleOrNull() ?: 0.0
    val precio = e.precioDe(b.producto)
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
            Titulo("Monto")
            Row(Modifier.clip(RoundedCornerShape(12.dp)).background(Color(0x12FFFFFF)).padding(3.dp)) {
                listOf(Modo.PESOS to "RD$", Modo.GALONES to "gal").forEach { (m, t) ->
                    Box(Modifier.heightIn(min = 44.dp).clip(RoundedCornerShape(10.dp)).background(if (b.modo == m) Paleta.SelFondo else Color.Transparent).clickable(role = androidx.compose.ui.semantics.Role.Button) { c.cambiarModo(m) }.padding(horizontal = 14.dp), contentAlignment = Alignment.Center) { Text(t, fontSize = 13.sp, fontWeight = FontWeight.Bold) }
                }
            }
        }
        Vidrio(Modifier.fillMaxWidth(), radio = 18.dp) {
            Text(if (b.modo == Modo.PESOS) dinero(n) else "${gal(n)} gal", fontSize = 38.sp, fontWeight = FontWeight.ExtraBold, textAlign = TextAlign.End, modifier = Modifier.fillMaxWidth())
            Text(
                if (b.modo == Modo.PESOS) (if (precio > 0) "≈ ${gal(n / precio)} gal de ${e.nombreProducto(b.producto)}" else "") else "≈ ${dinero(n * precio)}",
                fontSize = 12.sp, color = Paleta.tenue(), textAlign = TextAlign.End, modifier = Modifier.fillMaxWidth(),
            )
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            val ps = if (b.modo == Modo.PESOS) listOf("500" to "500", "1000" to "1,000", "2000" to "2,000") else listOf("5" to "5 gal", "10" to "10 gal", "20" to "20 gal")
            ps.forEach { (v, t) -> Opcion(Modifier.weight(1f).heightIn(min = 46.dp), seleccionada = b.entrada == v, onClick = { c.fijarEntrada(v) }) { Text(t, fontSize = 14.sp, fontWeight = FontWeight.Bold) } }
            // "Lleno" necesita confirmar con Wayne cómo se preautoriza sin monto en el Fusion.
            Opcion(Modifier.weight(1f).heightIn(min = 46.dp), activa = false, onClick = {}) { Text("Lleno", fontSize = 14.sp, fontWeight = FontWeight.Bold) }
        }
        listOf("1", "2", "3", "4", "5", "6", "7", "8", "9", "00", "0", "⌫").chunked(3).forEach { fila ->
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                fila.forEach { k -> Opcion(Modifier.weight(1f).heightIn(min = 54.dp).semantics { contentDescription = if (k == "⌫") "Borrar" else k }, onClick = { c.teclear(k) }) { Text(k, fontSize = 22.sp, fontWeight = FontWeight.Bold) } }
            }
        }
    }
}

@Composable
private fun PasoConfirmar(e: Estado) {
    val b = e.borrador
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        Titulo("Confirmar")
        Vidrio(Modifier.fillMaxWidth()) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.Bottom) {
                Text("Surtidor", fontSize = 14.sp, color = Paleta.tenue(.7f)); Text(pad2(b.cara ?: 0), fontSize = 44.sp, fontWeight = FontWeight.ExtraBold)
            }
            listOf("Producto" to e.nombreProducto(b.producto), "Pago" to b.pago.replaceFirstChar { it.uppercase() }, "Monto" to (b.monto?.let { dinero(it) } ?: "—"), "Comprobante" to "Consumo").forEach { (k, v) ->
                Row(Modifier.fillMaxWidth().padding(top = 10.dp), horizontalArrangement = Arrangement.SpaceBetween) { Text(k, fontSize = 16.sp, color = Paleta.tenue(.7f)); Text(v, fontSize = 16.sp, fontWeight = FontWeight.Bold) }
            }
        }
        Text("El surtidor queda reservado para este equipo hasta terminar la venta.", fontSize = 12.sp, color = Paleta.tenue(.62f), textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth())
    }
}

@Composable
private fun Seguimiento(e: Estado) {
    val v = e.venta ?: return
    val prod = e.nombreProducto(v.producto.takeIf { it > 0 } ?: e.borrador.producto)
    when (faseDe(e)) {
        Fase.AUTH, Fase.OPEN, Fase.DESP -> {
            val fase = faseDe(e)
            val (col, tit, txt) = when (fase) {
                Fase.AUTH -> Triple(Paleta.Lila, if (v.estado == "CANCELANDO") "Cancelando…" else "Autorizando…", "Enviando la preautorización al controlador.")
                Fase.OPEN -> Triple(Paleta.Ok, "Surtidor abierto", "Levanta la manguera y despacha.")
                else -> Triple(Paleta.Info, "Despachando", "Al colgar la manguera se cobra e imprime solo.")
            }
            Column(Modifier.fillMaxWidth().padding(top = 14.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp)) {
                Column(Modifier.size(132.dp).clip(CircleShape).background(col.copy(alpha = .14f)).border(2.dp, col, CircleShape), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
                    Text("SURTIDOR", fontSize = 12.sp, fontWeight = FontWeight.Bold, color = col); Text(pad2(v.cara), fontSize = 50.sp, fontWeight = FontWeight.ExtraBold)
                }
                Text(tit, fontSize = 26.sp, fontWeight = FontWeight.ExtraBold, color = col)
                Text(txt, fontSize = 15.sp, color = Paleta.tenue(.78f), textAlign = TextAlign.Center)
                if (e.reconectando) Text("↻ Reconectando… El despacho no se afecta.", fontSize = 13.sp, color = Paleta.Aviso)
                if (fase == Fase.DESP) {
                    val limite = v.montoPedido.takeIf { it > 0 } ?: e.borrador.monto ?: 0.0
                    Vidrio(Modifier.fillMaxWidth()) {
                        Text(dinero(v.monto), fontSize = 40.sp, fontWeight = FontWeight.ExtraBold)
                        Text("${gal(v.volumen)} gal · $prod", fontSize = 14.sp, color = Paleta.tenue(.72f))
                        Box(Modifier.padding(vertical = 8.dp).fillMaxWidth().height(8.dp).clip(RoundedCornerShape(4.dp)).background(Color(0x1AFFFFFF))) {
                            Box(Modifier.fillMaxWidth(if (limite > 0) (v.monto / limite).toFloat().coerceIn(0f, 1f) else 0f).height(8.dp).background(Paleta.Info))
                        }
                        if (limite > 0) Text("Preautorizado: ${dinero(limite)}", fontSize = 12.sp, color = Paleta.tenue(.62f))
                    }
                }
                if (fase == Fase.AUTH) CircularProgressIndicator(Modifier.size(30.dp), color = Paleta.Texto, strokeWidth = 3.dp)
            }
        }
        Fase.PAGO -> Column(Modifier.fillMaxWidth().padding(top = 10.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Text("MANGUERA COLGADA · SURTIDOR ${pad2(v.cara)}", fontSize = 13.sp, fontWeight = FontWeight.Bold, color = Paleta.tenue())
            Text(dinero(v.monto), fontSize = 46.sp, fontWeight = FontWeight.ExtraBold)
            Text("${gal(v.volumen)} gal de $prod · ${v.formaPago}", fontSize = 14.sp, color = Paleta.tenue(.72f))
            val cobrado = v.estado == "CERRADA"
            Etapa("Venta finalizada", "Recibida del controlador", 2)
            Etapa(if (cobrado) "Cobro registrado" else "Cobro pendiente", if (cobrado) "Cerrada en el POS" else if (v.estado == "COBRANDO") "Cobrando…" else "Toca Cobrar al recibir el pago", if (cobrado) 2 else if (v.estado == "COBRANDO") 1 else 0)
            Etapa("Imprimiendo comprobante", when (e.impresion) { Impresion.FALLO -> "No se pudo imprimir; la venta está cerrada" ; Impresion.IMPRESA -> "Impreso"; else -> "Consumo" },
                when (e.impresion) { Impresion.IMPRESA -> 2; Impresion.IMPRIMIENDO -> 1; Impresion.FALLO -> -1; else -> 0 })
        }
        Fase.LISTO -> Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(Modifier.size(64.dp).clip(CircleShape).background(Color(0x2E34D399)).border(1.dp, Color(0x8C34D399), CircleShape), contentAlignment = Alignment.Center) { Text("✓", fontSize = 30.sp, color = Paleta.OkClaro, fontWeight = FontWeight.ExtraBold) }
            Text("Venta completada", fontSize = 24.sp, fontWeight = FontWeight.ExtraBold)
            Column(Modifier.width(270.dp).clip(RoundedCornerShape(4.dp)).background(Color(0xFFFBFBF7)).padding(12.dp)) {
                Recibo58.formatear(e.estacion, e.sesion?.usuario?.nombre.orEmpty(), prod, v, Formato.fechaHora(v.creada)).forEach {
                    Text(it, fontFamily = FontFamily.Monospace, fontSize = 8.5.sp, color = Color(0xFF151515), softWrap = false)
                }
            }
        }
        Fase.FIN -> Column(Modifier.fillMaxWidth().padding(top = 60.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Text(Estados.texto(v.estado), fontSize = 26.sp, fontWeight = FontWeight.ExtraBold, color = Paleta.Aviso)
            Text("Surtidor ${pad2(v.cara)}", color = Paleta.tenue(.78f))
        }
    }
}

/** estado: 2 = hecho (✓), 1 = en curso (…), 0 = pendiente (·), -1 = falló (✕). */
@Composable
private fun Etapa(titulo: String, detalle: String, estado: Int) {
    val (icono, fondo, color, borde) = when (estado) {
        2 -> listOf("✓", Color(0x3834D399), Paleta.OkClaro, Color(0x14FFFFFF))
        1 -> listOf("…", Color(0x40818CF8), Paleta.Texto, Color(0x99818CF8))
        -1 -> listOf("✕", Color(0x40F87171), Paleta.Error, Color(0x80F87171))
        else -> listOf("·", Color(0x14FFFFFF), Paleta.Texto, Color(0x14FFFFFF))
    }
    Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(16.dp)).background(Color(0x0DFFFFFF)).border(1.dp, borde as Color, RoundedCornerShape(16.dp)).padding(horizontal = 16.dp, vertical = 14.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Box(Modifier.size(26.dp).clip(CircleShape).background(fondo as Color), contentAlignment = Alignment.Center) { Text(icono as String, fontSize = 14.sp, fontWeight = FontWeight.ExtraBold, color = color as Color) }
        Column { Text(titulo, fontSize = 15.sp, fontWeight = FontWeight.Bold); Text(detalle, fontSize = 12.sp, color = Paleta.tenue()) }
    }
}
