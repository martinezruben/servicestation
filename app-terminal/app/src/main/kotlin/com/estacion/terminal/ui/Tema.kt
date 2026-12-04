package com.estacion.terminal.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.material3.Typography
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.ExperimentalTextApi
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontVariation
import androidx.compose.ui.text.font.FontWeight
import com.estacion.terminal.R
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

/** Diseño del canvas de Ruben (PosAndroid.dc.html): tema oscuro con vidrio, violeta→azul. */
object Paleta {
    val Fondo = Color(0xFF090E1D)
    val Texto = Color(0xFFEAF0FF)
    val Violeta = Color(0xFF7C5CFF)
    val Azul = Color(0xFF2563EB)
    val Ok = Color(0xFF34D399)
    val OkClaro = Color(0xFF6EE7B7)
    val Aviso = Color(0xFFFBBF24)
    val Error = Color(0xFFFCA5A5)
    val Info = Color(0xFF60A5FA)
    val Lila = Color(0xFFC4B5FD)
    val SelFondo = Color(0x6B7C5CFF)       // rgba(124,92,255,.42)
    val SelBorde = Color(0xB3A78BFA)       // rgba(167,139,250,.7)
    val Borde = Color(0x24FFFFFF)          // blanco 14 %
    val Vidrio = Color(0x11FFFFFF)         // blanco 6.5 %
    val Suave = Color(0x14FFFFFF)          // blanco 8 %
    val Combustibles = listOf(Color(0xFF38BDF8), Color(0xFFA78BFA), Color(0xFF5EEAD4), Color(0xFFFBBF24), Color(0xFFF472B6))
    fun tenue(a: Float = .66f) = Texto.copy(alpha = a)
}

/** Inter (OFL, variable): un archivo, todos los pesos. minSdk 26 admite fuentes variables. */
@OptIn(ExperimentalTextApi::class)
val Inter = FontFamily(listOf(100, 200, 300, 400, 500, 600, 700, 800, 900).map { w ->
    Font(R.font.inter, FontWeight(w), variationSettings = FontVariation.Settings(FontVariation.weight(w)))
})

private fun tipografia(): Typography {
    val t = Typography()
    fun TextStyle.i() = copy(fontFamily = Inter)
    return t.copy(displayLarge = t.displayLarge.i(), displayMedium = t.displayMedium.i(), displaySmall = t.displaySmall.i(),
        headlineLarge = t.headlineLarge.i(), headlineMedium = t.headlineMedium.i(), headlineSmall = t.headlineSmall.i(),
        titleLarge = t.titleLarge.i(), titleMedium = t.titleMedium.i(), titleSmall = t.titleSmall.i(),
        bodyLarge = t.bodyLarge.i(), bodyMedium = t.bodyMedium.i(), bodySmall = t.bodySmall.i(),
        labelLarge = t.labelLarge.i(), labelMedium = t.labelMedium.i(), labelSmall = t.labelSmall.i())
}

@Composable
fun TemaTerminal(contenido: @Composable () -> Unit) {
    val esquema = darkColorScheme(primary = Paleta.Violeta, background = Paleta.Fondo, surface = Paleta.Fondo, onBackground = Paleta.Texto, onSurface = Paleta.Texto, error = Paleta.Error)
    MaterialTheme(colorScheme = esquema, typography = tipografia()) { Surface(Modifier.fillMaxSize(), color = Paleta.Fondo) { Fondo(contenido) } }
}

/** Fondo con los dos resplandores del diseño (violeta arriba a la izquierda, azul a la derecha). */
@Composable
private fun Fondo(contenido: @Composable () -> Unit) {
    Box(
        Modifier.fillMaxSize().drawBehind {
            drawRect(Brush.radialGradient(listOf(Color(0x6B7C5CFF), Color.Transparent), Offset(0f, -size.height * .05f), size.width * 1.1f))
            drawRect(Brush.radialGradient(listOf(Color(0x4D2563EB), Color.Transparent), Offset(size.width, size.height * .7f), size.width * 1.0f))
        },
    ) { contenido() }
}

@Composable
fun Vidrio(modifier: Modifier = Modifier, radio: Dp = 20.dp, contenido: @Composable ColumnScope.() -> Unit) {
    Column(modifier.clip(RoundedCornerShape(radio)).background(Paleta.Vidrio).border(1.dp, Color(0x21FFFFFF), RoundedCornerShape(radio)).padding(16.dp), content = contenido)
}

private fun Modifier.pulsable(activo: Boolean, forma: RoundedCornerShape, onClick: () -> Unit) =
    this.clip(forma).alpha(if (activo) 1f else .4f).clickable(enabled = activo, role = Role.Button, onClick = onClick)

/** Botón principal: degradado violeta→azul, ≥ 58 dp (guantes y sol). */
@Composable
fun BotonGrande(texto: String, modifier: Modifier = Modifier, activo: Boolean = true, alto: Dp = 58.dp, tam: TextUnit = 17.sp, onClick: () -> Unit) {
    val f = RoundedCornerShape(16.dp)
    Box(modifier.heightIn(min = alto).pulsable(activo, f, onClick).background(Brush.linearGradient(listOf(Paleta.Violeta, Paleta.Azul))), contentAlignment = Alignment.Center) {
        Text(texto, fontSize = tam, fontWeight = FontWeight.ExtraBold, color = Color.White, textAlign = TextAlign.Center, modifier = Modifier.padding(horizontal = 12.dp))
    }
}

@Composable
fun BotonSec(texto: String, modifier: Modifier = Modifier, activo: Boolean = true, alto: Dp = 52.dp, tam: TextUnit = 15.sp, onClick: () -> Unit) {
    val f = RoundedCornerShape(16.dp)
    Box(modifier.heightIn(min = alto).pulsable(activo, f, onClick).background(Paleta.Suave).border(1.dp, Color(0x29FFFFFF), f), contentAlignment = Alignment.Center) {
        Text(texto, fontSize = tam, fontWeight = FontWeight.Bold, color = Paleta.Texto, textAlign = TextAlign.Center, modifier = Modifier.padding(horizontal = 8.dp))
    }
}

/** Opción seleccionable (surtidor, producto, pago, teclas): borde tenue; seleccionada = violeta translúcido. */
@Composable
fun Opcion(modifier: Modifier = Modifier, seleccionada: Boolean = false, activa: Boolean = true, onClick: () -> Unit, contenido: @Composable RowScope.() -> Unit) {
    val f = RoundedCornerShape(16.dp)
    Row(
        modifier.pulsable(activa, f, onClick).background(if (seleccionada) Paleta.SelFondo else Color(0x0FFFFFFF)).border(BorderStroke(1.dp, if (seleccionada) Paleta.SelBorde else Paleta.Borde), f),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.Center, content = contenido,
    )
}

@Composable
fun Titulo(texto: String, extra: String? = null) {
    Text(
        androidx.compose.ui.text.buildAnnotatedString {
            append(texto)
            if (extra != null) withStyle(androidx.compose.ui.text.SpanStyle(color = Paleta.tenue(.55f), fontWeight = FontWeight.SemiBold)) { append(" · $extra") }
        },
        fontSize = 24.sp, fontWeight = FontWeight.ExtraBold, color = Paleta.Texto,
    )
}
