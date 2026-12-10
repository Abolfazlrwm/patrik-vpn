package com.patrikvpn.android.ui

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.core.content.ContextCompat
import androidx.core.net.toUri
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.patrikvpn.android.LocaleSupport
import com.patrikvpn.android.ui.theme.PatrikTheme
import com.patrikvpn.android.ui.theme.isDarkTheme

/** Platform actions the Compose UI needs from its host activity. */
interface HostActions {
    /** Requests VPN consent if needed, then connects. */
    fun connect(serverId: String?)
    fun openVpnSettings()
    fun openUrl(url: String)
    fun copyToClipboard(label: String, text: String)
    fun languageChanged()
}

class MainActivity : ComponentActivity(), HostActions {
    private val vm: MainViewModel by viewModels()
    private var pendingServer: String? = null

    private val vpnConsent = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode == RESULT_OK) vm.connect(pendingServer)
        pendingServer = null
    }

    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { }

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(LocaleSupport.wrap(newBase))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent {
            val settings by vm.settings.collectAsStateWithLifecycle()
            val dark = isDarkTheme(settings.theme)
            LaunchedEffect(dark) {
                val style = if (dark) {
                    SystemBarStyle.dark(Color.TRANSPARENT)
                } else {
                    SystemBarStyle.light(Color.TRANSPARENT, Color.TRANSPARENT)
                }
                enableEdgeToEdge(statusBarStyle = style, navigationBarStyle = style)
            }
            PatrikTheme(settings.theme) {
                PatrikRoot(vm, this)
            }
        }
    }

    override fun connect(serverId: String?) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && vm.settings.value.notifications &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        val consent = VpnService.prepare(this)
        if (consent == null) {
            vm.connect(serverId)
        } else {
            pendingServer = serverId
            vpnConsent.launch(consent)
        }
    }

    override fun openVpnSettings() {
        startSafely(Intent(Settings.ACTION_VPN_SETTINGS))
    }

    override fun openUrl(url: String) {
        startSafely(Intent(Intent.ACTION_VIEW, url.toUri()))
    }

    override fun copyToClipboard(label: String, text: String) {
        getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(label, text))
    }

    override fun languageChanged() {
        if (LocaleSupport.needsRecreate) recreate()
    }

    private fun startSafely(intent: Intent) {
        try {
            startActivity(intent)
        } catch (e: ActivityNotFoundException) {
            // Nothing to open on this device (e.g. no browser); the UI already explains the step.
        }
    }
}
