package com.patrikvpn.android.ui

import android.icu.util.ULocale
import java.text.DateFormat
import java.text.NumberFormat
import java.time.OffsetDateTime
import java.util.Date
import java.util.Locale
import kotlin.math.roundToLong

/** Locale-aware formatting (Persian digits and the Solar Hijri calendar for "fa"). */
object Format {
    private val UNITS = arrayOf("B", "KB", "MB", "GB", "TB")

    fun number(value: Long, locale: Locale): String = NumberFormat.getIntegerInstance(locale).format(value)

    fun decimal(value: Double, locale: Locale, digits: Int = 1): String {
        val format = NumberFormat.getNumberInstance(locale)
        format.maximumFractionDigits = digits
        format.minimumFractionDigits = 0
        return format.format(value)
    }

    fun bytes(bytes: Long, locale: Locale): String {
        var value = bytes.coerceAtLeast(0).toDouble()
        var unit = 0
        while (value >= 1024 && unit < UNITS.lastIndex) {
            value /= 1024
            unit++
        }
        val digits = if (unit == 0 || value >= 100) 0 else 1
        return decimal(value, locale, digits) + " " + UNITS[unit]
    }

    fun rate(bytesPerSecond: Long, locale: Locale): String = bytes(bytesPerSecond, locale) + "/s"

    fun duration(millis: Long, locale: Locale): String {
        val total = (millis / 1000).coerceAtLeast(0)
        return String.format(locale, "%02d:%02d:%02d", total / 3600, total / 60 % 60, total % 60)
    }

    fun latency(ms: Double?, locale: Locale): String =
        if (ms == null) "—" else number(ms.roundToLong(), locale) + " ms"

    fun percent(value: Double, locale: Locale): String =
        NumberFormat.getPercentInstance(locale).format(value / 100.0)

    /** Flag emoji from an ISO 3166-1 alpha-2 code (regional indicator symbols). */
    fun flag(countryCode: String): String {
        val code = countryCode.uppercase(Locale.ROOT)
        if (code.length != 2 || !code.all { it in 'A'..'Z' }) return "🌐"
        return code.map { String(Character.toChars(0x1F1E6 + (it - 'A'))) }.joinToString("")
    }

    fun country(code: String, locale: Locale): String = runCatching {
        Locale.Builder().setRegion(code.uppercase(Locale.ROOT)).build().getDisplayCountry(locale)
    }.getOrNull()?.takeIf { it.isNotBlank() } ?: code.uppercase(Locale.ROOT)

    fun serverLabel(name: String, city: String, countryCode: String): String =
        listOf(city.ifBlank { name }, countryCode.uppercase(Locale.ROOT)).filter { it.isNotBlank() }.joinToString(", ")

    fun date(iso: String?, locale: Locale): String {
        if (iso.isNullOrBlank()) return "—"
        val millis = runCatching { OffsetDateTime.parse(iso).toInstant().toEpochMilli() }.getOrNull() ?: return iso
        return if (locale.language == "fa") {
            android.icu.text.DateFormat
                .getDateInstance(android.icu.text.DateFormat.MEDIUM, ULocale("fa_IR@calendar=persian"))
                .format(Date(millis))
        } else {
            DateFormat.getDateInstance(DateFormat.MEDIUM, locale).format(Date(millis))
        }
    }
}
