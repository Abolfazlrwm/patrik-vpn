package com.patrikvpn.android

import android.content.Context
import android.os.Build
import com.patrikvpn.android.data.ApiClient
import com.patrikvpn.android.data.SecureStore
import com.patrikvpn.android.data.ServerRepository
import com.patrikvpn.android.data.SessionRepository
import com.patrikvpn.android.data.SettingsStore
import com.patrikvpn.android.vpn.TunnelController
import kotlinx.serialization.json.Json

/** Composition root: one instance per process, created by [PatrikApp]. */
class AppContainer(context: Context) {
    private val app = context.applicationContext

    val json: Json = ApiClient.defaultJson()
    val appVersion: String = BuildConfig.VERSION_NAME
    val secureStore = SecureStore(app)
    val settings = SettingsStore(app)
    val api = ApiClient(
        baseUrl = BuildConfig.API_BASE_URL,
        tokens = secureStore,
        json = json,
        // No device model or OS build: only what is needed for support triage.
        userAgent = "PatrikVPN-Android/$appVersion",
    )
    val session = SessionRepository(
        api = api,
        store = secureStore,
        settings = settings,
        json = json,
        deviceName = deviceName(),
        appVersion = appVersion,
    )
    val servers = ServerRepository(api)
    val tunnel = TunnelController(
        context = app,
        api = api,
        session = session,
        servers = servers,
        settings = settings,
        store = secureStore,
        json = json,
        appVersion = appVersion,
    )

    /** Device name shown in the account's device list (user-editable on the web). */
    private fun deviceName(): String {
        val model = Build.MODEL.orEmpty().trim()
        return if (model.isEmpty()) "Android device" else "Android ($model)".take(64)
    }
}
