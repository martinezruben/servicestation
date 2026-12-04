package com.estacion.terminal

import com.estacion.terminal.data.ErrorPos
import com.estacion.terminal.data.Registro
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test

class RegistroTest {
    private lateinit var srv: MockWebServer
    @Before fun antes() { srv = MockWebServer().also { it.start() } }
    @After fun despues() { srv.shutdown() }

    @Test fun mandaDispositivoYCodigoSinClaveYDevuelveLaClave() = runBlocking {
        srv.enqueue(MockResponse().setResponseCode(201).setBody("""{"terminal":{"id":"t-1"},"clave":"tk_nueva"}"""))
        val clave = Registro.registrar(srv.url("/").toString(), "serial:ABC", "123456")
        assertEquals("tk_nueva", clave)
        val r = srv.takeRequest()
        assertEquals("/v1/terminales/registro", r.path); assertEquals("POST", r.method)
        assertNull("todavía no tiene clave", r.getHeader("X-Terminal-Key"))
        val b = r.body.readUtf8()
        assertTrue(b.contains("\"dispositivo\":\"serial:ABC\"")); assertTrue(b.contains("\"codigo\":\"123456\""))
    }

    @Test fun elErrorDelPosLlegaTalCual() {
        srv.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"la terminal no está en la IP registrada en el BOS","codigo":"IP_NO_COINCIDE"}"""))
        val e = assertThrows(ErrorPos::class.java) { runBlocking { Registro.registrar(srv.url("/").toString(), "serial:ABC", "123456") } }
        assertEquals(403, e.codigo); assertTrue(e.message!!.contains("IP registrada"))
    }

    @Test fun unaRespuestaSinClaveSeRechaza() {
        srv.enqueue(MockResponse().setResponseCode(201).setBody("""{"terminal":{}}"""))
        assertThrows(ErrorPos::class.java) { runBlocking { Registro.registrar(srv.url("/").toString(), "serial:ABC", "123456") } }
    }
}
