package com.patrikvpn.android.data

import android.content.Context
import android.content.SharedPreferences
import androidx.core.content.edit
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

enum class SplitMode { OFF, EXCLUDE, INCLUDE }

enum class ThemeMode { DARK, LIGHT, SYSTEM }

/** Non-secret user preferences. Secrets live in [SecureStore]. */
data class AppSettings(
    val selectedServerId: String? = null,
    val privacyMode: String = "standard",
    val allowLan: Boolean = true,
    val blockIpv6Leaks: Boolean = true,
    val autoReconnect: Boolean = true,
    val keyRotationHours: Int = 720,
    val autoConnectOnBoot: Boolean = false,
    val splitMode: SplitMode = SplitMode.OFF,
    val splitApps: Set<String> = emptySet(),
    val favorites: Set<String> = emptySet(),
    val recents: List<String> = emptyList(),
    val notifications: Boolean = true,
    val theme: ThemeMode = ThemeMode.DARK,
    val language: String = "",
    /** The user wants the VPN up; used to restore it after process death or reboot. */
    val wantConnected: Boolean = false,
    val keyCreatedAt: Long = 0L,
)

class SettingsStore(context: Context) {
    private val prefs: SharedPreferences = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
    private val state = MutableStateFlow(load())

    val settings: StateFlow<AppSettings> = state.asStateFlow()
    val current: AppSettings get() = state.value

    fun update(transform: (AppSettings) -> AppSettings) {
        synchronized(this) {
            val next = transform(state.value)
            if (next != state.value) {
                save(next)
                state.value = next
            }
        }
    }

    /** Applies the concrete settings of a server-defined privacy mode. */
    fun applyPrivacyMode(mode: PrivacyMode) = update {
        it.copy(
            privacyMode = mode.id,
            allowLan = mode.settings.allowLan,
            blockIpv6Leaks = mode.settings.blockIpv6Leaks,
            autoReconnect = mode.settings.autoReconnect,
            keyRotationHours = mode.settings.keyRotationHours,
        )
    }

    fun addRecent(serverId: String) = update {
        it.copy(recents = (listOf(serverId) + it.recents.filter { id -> id != serverId }).take(MAX_RECENTS))
    }

    fun toggleFavorite(serverId: String) = update {
        it.copy(favorites = if (serverId in it.favorites) it.favorites - serverId else it.favorites + serverId)
    }

    private fun load(): AppSettings = AppSettings(
        selectedServerId = prefs.getString("selected_server", null),
        privacyMode = prefs.getString("privacy_mode", "standard") ?: "standard",
        allowLan = prefs.getBoolean("allow_lan", true),
        blockIpv6Leaks = prefs.getBoolean("block_ipv6", true),
        autoReconnect = prefs.getBoolean("auto_reconnect", true),
        keyRotationHours = prefs.getInt("key_rotation_hours", 720),
        autoConnectOnBoot = prefs.getBoolean("auto_connect_boot", false),
        splitMode = enumOr(prefs.getString("split_mode", null), SplitMode.OFF),
        splitApps = prefs.getStringSet("split_apps", emptySet())?.toSet() ?: emptySet(),
        favorites = prefs.getStringSet("favorites", emptySet())?.toSet() ?: emptySet(),
        recents = prefs.getString("recents", "").orEmpty().split(',').filter { it.isNotBlank() },
        notifications = prefs.getBoolean("notifications", true),
        theme = enumOr(prefs.getString("theme", null), ThemeMode.DARK),
        language = prefs.getString(KEY_LANGUAGE, "") ?: "",
        wantConnected = prefs.getBoolean("want_connected", false),
        keyCreatedAt = prefs.getLong("key_created_at", 0L),
    )

    private fun save(s: AppSettings) {
        prefs.edit {
            putString("selected_server", s.selectedServerId)
            putString("privacy_mode", s.privacyMode)
            putBoolean("allow_lan", s.allowLan)
            putBoolean("block_ipv6", s.blockIpv6Leaks)
            putBoolean("auto_reconnect", s.autoReconnect)
            putInt("key_rotation_hours", s.keyRotationHours)
            putBoolean("auto_connect_boot", s.autoConnectOnBoot)
            putString("split_mode", s.splitMode.name)
            putStringSet("split_apps", s.splitApps)
            putStringSet("favorites", s.favorites)
            putString("recents", s.recents.joinToString(","))
            putBoolean("notifications", s.notifications)
            putString("theme", s.theme.name)
            putString(KEY_LANGUAGE, s.language)
            putBoolean("want_connected", s.wantConnected)
            putLong("key_created_at", s.keyCreatedAt)
        }
    }

    private inline fun <reified T : Enum<T>> enumOr(name: String?, fallback: T): T =
        enumValues<T>().firstOrNull { it.name == name } ?: fallback

    companion object {
        private const val PREFS = "patrik_settings"
        private const val KEY_LANGUAGE = "language"
        private const val MAX_RECENTS = 5

        /** Read before any activity is created (locale wrapping on Android < 13). */
        fun languageTag(context: Context): String =
            context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(KEY_LANGUAGE, "") ?: ""
    }
}
