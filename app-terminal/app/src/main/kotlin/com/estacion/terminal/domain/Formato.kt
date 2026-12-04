package com.estacion.terminal.domain

import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter

/** Fechas del POS (ISO-8601) a la hora local de la estación (America/Santo_Domingo, UTC-4 todo el año). */
object Formato {
    private val zona = ZoneId.of("America/Santo_Domingo")
    private val hm = DateTimeFormatter.ofPattern("HH:mm")
    private val completa = DateTimeFormatter.ofPattern("dd/MM/yyyy HH:mm")

    private fun parse(iso: String) = runCatching { OffsetDateTime.parse(iso).atZoneSameInstant(zona) }.getOrNull()
    fun hora(iso: String) = parse(iso)?.format(hm) ?: ""
    fun fechaHora(iso: String) = parse(iso)?.format(completa) ?: ""
}
