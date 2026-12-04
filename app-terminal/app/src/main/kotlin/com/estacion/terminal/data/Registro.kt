package com.estacion.terminal.data

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.Json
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
 * Registro de la terminal contra el POS (docs/REGISTRO_TERMINALES.md): la terminal manda su identificador de dispositivo
 * y el código de 6 dígitos que el POS mostró en "Registrar esta terminal". El POS comprueba el dispositivo y la IP
 * dados de alta en el BOS y devuelve la clave de la terminal UNA sola vez (sin cabecera X-Terminal-Key: todavía no la tiene).
 */
object Registro {
    private val cliente = OkHttpClient.Builder().callTimeout(15, TimeUnit.SECONDS).build()

    suspend fun registrar(base: String, dispositivo: String, codigo: String, http: OkHttpClient = cliente): String = withContext(Dispatchers.IO) {
        val cuerpo = buildJsonObject { put("dispositivo", dispositivo); put("codigo", codigo) }.toString().toRequestBody("application/json".toMediaType())
        val req = Request.Builder().url(base.trimEnd('/') + "/v1/terminales/registro").post(cuerpo).build()
        try {
            http.newCall(req).execute().use { r ->
                val texto = r.body?.string().orEmpty()
                val j = try { Json.parseToJsonElement(texto).jsonObject } catch (_: Exception) { null }
                if (r.code >= 400) throw ErrorPos(r.code, j?.get("error")?.jsonPrimitive?.contentOrNull ?: "Error ${r.code}", null)
                j?.get("clave")?.jsonPrimitive?.contentOrNull?.takeIf { it.isNotBlank() } ?: throw ErrorPos(r.code, "Respuesta del POS sin clave", null)
            }
        } catch (e: IOException) {
            throw SinConexion(e)
        }
    }
}
