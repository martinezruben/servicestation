package com.estacion.terminal

import com.estacion.terminal.data.ErrorPos
import com.estacion.terminal.data.PosApi
import com.estacion.terminal.data.SinConexion
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.SocketPolicy
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import kotlinx.coroutines.flow.toList
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test

class PosApiTest {
    private lateinit var srv: MockWebServer
    private lateinit var api: PosApi

    @Before fun antes() { srv = MockWebServer().also { it.start() }; api = PosApi(srv.url("/").toString(), "tk_clave") }
    @After fun despues() { srv.shutdown() }

    private fun ok(cuerpo: String, codigo: Int = 200) = MockResponse().setResponseCode(codigo).setBody(cuerpo)

    @Test fun sesionGuardaTokenYLoEnviaJuntoConLaClaveDeTerminal() = runBlocking {
        srv.enqueue(ok("""{"token":"abc","usuario":{"id":"u1","nombre":"Pedro","perfil":{"x":1}},"terminal":"T1","permisos":["venta.crear"],"pin_temporal":false}""", 201))
        srv.enqueue(ok("""{"caras":[{"cara":1,"estado":"FDC_READY","ocupada":false,"disponible":true}]}"""))
        val s = api.abrirSesion("2468")
        assertEquals("Pedro", s.usuario.nombre); assertTrue(s.puede("venta.crear")); assertFalse(s.puede("venta.cobrar"))
        val login = srv.takeRequest()
        assertEquals("tk_clave", login.getHeader("X-Terminal-Key")); assertNull(login.getHeader("Authorization"))
        assertTrue(login.body.readUtf8().contains("\"pin\":\"2468\""))
        assertTrue(api.caras().single().disponible)
        val r = srv.takeRequest()
        assertEquals("Bearer abc", r.getHeader("Authorization")); assertEquals("tk_clave", r.getHeader("X-Terminal-Key"))
    }

    @Test fun errorDelPosSeConvierteEnErrorPosConSuMensaje() = runBlocking {
        srv.enqueue(ok("""{"error":"cara ocupada"}""", 409))
        val e = runCatching { api.crearVenta("r1", 1, 3, "efectivo", 500.0) }.exceptionOrNull() as ErrorPos
        assertEquals(409, e.codigo); assertEquals("cara ocupada", e.message)
    }

    @Test fun bloqueoTraeRetryAfter() = runBlocking {
        srv.enqueue(MockResponse().setResponseCode(429).setHeader("Retry-After", "120").setBody("""{"error":"bloqueada"}"""))
        val e = runCatching { api.abrirSesion("1111") }.exceptionOrNull() as ErrorPos
        assertEquals(120, e.reintentarEnSeg)
    }

    @Test fun crearVentaReintentaConElMismoRequestIdSiLaRespuestaNoLlega() = runBlocking {
        srv.enqueue(MockResponse().setSocketPolicy(SocketPolicy.DISCONNECT_AFTER_REQUEST))
        srv.enqueue(ok("""{"id":"v1","cara":1,"estado":"AUTORIZADA","forma_pago":"efectivo"}""", 201))
        val v = api.crearVenta("req-123", 1, 3, "efectivo", 500.0)
        assertEquals("v1", v.id)
        val a = srv.takeRequest().body.readUtf8(); val b = srv.takeRequest().body.readUtf8()
        assertEquals(a, b); assertTrue(a.contains("\"request_id\":\"req-123\""))
    }

    @Test fun sinRespuestaTrasTodosLosIntentosEsSinConexion() = runBlocking {
        repeat(3) { srv.enqueue(MockResponse().setSocketPolicy(SocketPolicy.DISCONNECT_AFTER_REQUEST)) }
        assertTrue(runCatching { api.crearVenta("r", 1, 3, "efectivo", 1.0) }.exceptionOrNull() is SinConexion)
    }

    @Test fun ultimaVentaSin404EsNulo() = runBlocking {
        srv.enqueue(ok("""{"error":"sin ventas"}""", 404))
        assertNull(api.ultimaVenta())
    }

    @Test fun estadoNoNecesitaSesion() = runBlocking {
        srv.enqueue(ok("""{"fusion_conectado":true}"""))
        assertTrue(api.estado()); assertNull(srv.takeRequest().getHeader("Authorization"))
    }

    @Test fun eventosLeeVentaEstadoPorWebSocketConCabeceras() = runBlocking {
        srv.enqueue(MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                webSocket.send("""{"tipo":"hola","seq":1,"perdido":false}""")
                webSocket.send("""{"seq":2,"tipo":"venta.estado","datos":{"id":"v9","cara":1,"estado":"COLGADA"}}""")
                webSocket.send("basura que no es json")
                webSocket.close(1000, "fin")
            }
        }))
        val lista = api.eventos().toList()
        assertEquals(listOf("hola" to null, "venta.estado" to "v9"), lista.map { it.tipo to it.ventaId })
        assertEquals("tk_clave", srv.takeRequest().getHeader("X-Terminal-Key"))
    }
}
