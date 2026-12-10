package com.patrikvpn.android.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import com.patrikvpn.android.data.ThemeMode

/** Semantic status colours shared with the web/desktop design tokens (packages/ui). */
@Immutable
data class StatusColors(val ok: Color, val warn: Color, val danger: Color, val info: Color)

private val DarkStatus = StatusColors(Color(0xFF34D399), Color(0xFFFBBF24), Color(0xFFF87171), Color(0xFF60A5FA))
private val LightStatus = StatusColors(Color(0xFF059669), Color(0xFFB45309), Color(0xFFDC2626), Color(0xFF2563EB))

val LocalStatusColors = staticCompositionLocalOf { DarkStatus }

private val DarkColors = darkColorScheme(
    primary = Color(0xFF4F8CFF),
    onPrimary = Color(0xFF06101F),
    primaryContainer = Color(0xFF1B2B4A),
    onPrimaryContainer = Color(0xFFE8EEFC),
    secondary = Color(0xFF79A8FF),
    onSecondary = Color(0xFF06101F),
    secondaryContainer = Color(0xFF1B2B4A),
    onSecondaryContainer = Color(0xFFE8EEFC),
    background = Color(0xFF070B14),
    onBackground = Color(0xFFE8EEFC),
    surface = Color(0xFF070B14),
    onSurface = Color(0xFFE8EEFC),
    surfaceVariant = Color(0xFF152036),
    onSurfaceVariant = Color(0xFF93A3C4),
    surfaceContainerLowest = Color(0xFF070B14),
    surfaceContainerLow = Color(0xFF0B111E),
    surfaceContainer = Color(0xFF0E1525),
    surfaceContainerHigh = Color(0xFF121B2E),
    surfaceContainerHighest = Color(0xFF152036),
    outline = Color(0xFF2C3C5E),
    outlineVariant = Color(0xFF22304D),
    error = Color(0xFFF87171),
    onError = Color(0xFF1F0606),
    errorContainer = Color(0xFF3B1414),
    onErrorContainer = Color(0xFFFECACA),
)

private val LightColors = lightColorScheme(
    primary = Color(0xFF2563EB),
    onPrimary = Color(0xFFFFFFFF),
    primaryContainer = Color(0xFFDCE7FF),
    onPrimaryContainer = Color(0xFF0D1526),
    secondary = Color(0xFF1D4ED8),
    onSecondary = Color(0xFFFFFFFF),
    secondaryContainer = Color(0xFFDCE7FF),
    onSecondaryContainer = Color(0xFF0D1526),
    background = Color(0xFFF6F8FC),
    onBackground = Color(0xFF0D1526),
    surface = Color(0xFFF6F8FC),
    onSurface = Color(0xFF0D1526),
    surfaceVariant = Color(0xFFEEF2FA),
    onSurfaceVariant = Color(0xFF50607F),
    surfaceContainerLowest = Color(0xFFFFFFFF),
    surfaceContainerLow = Color(0xFFFBFCFE),
    surfaceContainer = Color(0xFFFFFFFF),
    surfaceContainerHigh = Color(0xFFF1F4FA),
    surfaceContainerHighest = Color(0xFFEEF2FA),
    outline = Color(0xFFB8C4DC),
    outlineVariant = Color(0xFFD5DDEE),
    error = Color(0xFFDC2626),
    onError = Color(0xFFFFFFFF),
    errorContainer = Color(0xFFFEE2E2),
    onErrorContainer = Color(0xFF450A0A),
)

@Composable
fun isDarkTheme(mode: ThemeMode): Boolean = when (mode) {
    ThemeMode.DARK -> true
    ThemeMode.LIGHT -> false
    ThemeMode.SYSTEM -> isSystemInDarkTheme()
}

@Composable
fun PatrikTheme(mode: ThemeMode, content: @Composable () -> Unit) {
    val dark = isDarkTheme(mode)
    CompositionLocalProvider(LocalStatusColors provides if (dark) DarkStatus else LightStatus) {
        MaterialTheme(colorScheme = if (dark) DarkColors else LightColors, content = content)
    }
}
