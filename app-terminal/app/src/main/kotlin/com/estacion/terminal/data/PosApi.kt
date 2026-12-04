package com.estacion.terminal.data

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.withContext
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.IOException
import java.util.concurrent.TimeUnit

/**
 * Cliente REST del POS (contratos/openapi.yaml). Toda petición lleva X-Terminal-Key; las demás, el token de sesión.
 * La creación de venta se reintenta con el MISMO request_id si la respuesta no llega: el POS devuelve la venta original.
 */
class PosApi(
    base: String,
    private val claveTerminal: String,
    private val http: OkHttpClient = OkHttpClient.Builder().callTimeout(15, TimeUnit.SECONDS).build(),
    private val intentosCrear: Int = 3,
) : Pos {
    private val base = base.trimEnd('/')
    private val json = Json { ignoreUnknownKeys = true }
    private val tipoJson = "application/json".toMediaType()

    @Volatile
    var token: String? = null

    private suspend fun llamar(metodo: String, ruta: String, cuerpo: JsonObject? = null, conSesion: Boolean = true): String =
        withContext(Dispatchers.IO) {
            val b = Request.Builder().url(base + ruta).header("X-Terminal-Key", claveTerminal)
            if (conSesion) token?.let { b.header("Authorization", "Bearer $it") }
            val rb = cuerpo?.toString()?.toRequestBody(tipoJson)
            b.method(metodo, rb ?: if (metodo == "POST" || metodo == "PUT") "".toRequestBody(tipoJson) else null)
            try {
                http.newCall(b.build()).execute().use { r ->
                    val texto = r.body?.string().orEmpty()
                    if (r.code >= 400) throw ErrorPos(r.code, mensajeDe(texto, r.code), r.header("Retry-After")?.toIntOrNull())
                    texto
                }
            } catch (e: IOException) {
                throw SinConexion(e)
            }
        }

    private fun mensajeDe(texto: String, codigo: Int): String = try {
        json.parseToJsonElement(texto).jsonObject["error"]?.jsonPrimitive?.contentOrNull ?: "Error $codigo"
    } catch (_: Exception) {
        "Error $codigo"
    }

    override suspend fun estado(): Boolean =
        json.parseToJsonElement(llamar("GET", "/v1/estado", conSesion = false)).jsonObject["fusion_conectado"]?.jsonPrimitive?.booleanOrNull ?: false

    override suspend fun abrirSesion(pin: String): Sesion {
        val s = json.decodeFromString(Sesion.serializer(), llamar("POST", "/v1/sesion", buildJsonObject { put("pin", pin) }, conSesion = false))
        token = s.token
        return s
    }

    override suspend fun cambiarPin(actual: String, nuevo: String) {
        llamar("POST", "/v1/sesion/pin", buildJsonObject { put("pin_actual", actual); put("pin_nuevo", nuevo) })
    }

    override suspend fun cerrarSesion() {
        try { llamar("DELETE", "/v1/sesion") } finally { token = null }
    }

    override suspend fun caras(): List<Cara> =
        json.decodeFromJsonElement(ListSerializer(Cara.serializer()), json.parseToJsonElement(llamar("GET", "/v1/caras")).jsonObject["caras"]!!)

    override suspend fun precios(): List<Precio> =
        json.decodeFromJsonElement(ListSerializer(Precio.serializer()), json.parseToJsonElement(llamar("GET", "/v1/precios")).jsonObject["precios"]!!)

    override suspend fun ultimaVenta(): Venta? = try {
        json.decodeFromString(Venta.serializer(), llamar("GET", "/v1/ventas/ultima"))
    } catch (e: ErrorPos) {
        if (e.codigo == 404) null else throw e
    }

    override suspend fun crearVenta(requestId: String, cara: Int, producto: Int, formaPago: String, monto: Double): Venta {
        val cuerpo = buildJsonObject {
            put("request_id", requestId); put("cara", cara); put("producto", producto); put("forma_pago", formaPago); put("monto", monto)
        }
        var ultimo: SinConexion? = null
        repeat(intentosCrear) {
            try {
                return json.decodeFromString(Venta.serializer(), llamar("POST", "/v1/ventas", cuerpo))
            } catch (e: SinConexion) {
                ultimo = e
            }
        }
        throw ultimo!!
    }

    override suspend fun venta(id: String): Venta = json.decodeFromString(Venta.serializer(), llamar("GET", "/v1/ventas/$id"))
    override suspend fun cobrar(id: String): Venta = json.decodeFromString(Venta.serializer(), llamar("POST", "/v1/ventas/$id/cobro"))
    override suspend fun cancelar(id: String): Venta = json.decodeFromString(Venta.serializer(), llamar("DELETE", "/v1/ventas/$id"))

    /** WebSocket con las mismas cabeceras que REST. El primer mensaje es `hola`; luego `{seq,tipo,datos}`. */
    override fun eventos(): Flow<EventoPos> = callbackFlow {
        val b = Request.Builder().url("$base/v1/eventos").header("X-Terminal-Key", claveTerminal)
        token?.let { b.header("Authorization", "Bearer $it") }
        val ws = http.newBuilder().callTimeout(0, TimeUnit.SECONDS).pingInterval(20, TimeUnit.SECONDS).build().newWebSocket(b.build(), object : WebSocketListener() {
            override fun onMessage(webSocket: WebSocket, text: String) {
                val o = try { json.parseToJsonElement(text).jsonObject } catch (_: Exception) { return }
                val tipo = o["tipo"]?.jsonPrimitive?.contentOrNull ?: return
                val id = (o["datos"] as? JsonObject)?.get("id")?.jsonPrimitive?.contentOrNull
                trySend(EventoPos(tipo, id))
            }
            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) { webSocket.close(code, null); close() }
            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) { close() }
            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { close(SinConexion(t)) }
        })
        awaitClose { ws.cancel() }
    }
}
