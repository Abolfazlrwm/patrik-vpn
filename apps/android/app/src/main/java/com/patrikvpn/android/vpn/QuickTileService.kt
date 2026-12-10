package com.patrikvpn.android.vpn

import android.annotation.SuppressLint
import android.app.PendingIntent
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import com.patrikvpn.android.PatrikApp
import com.patrikvpn.android.R
import com.patrikvpn.android.ui.MainActivity
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch

/** Quick Settings tile: connect / disconnect without opening the app. */
class QuickTileService : TileService() {
    private var observer: Job? = null

    private val container get() = (application as PatrikApp).container

    override fun onStartListening() {
        super.onStartListening()
        observer = CoroutineScope(Dispatchers.Main.immediate).launch {
            container.tunnel.vpnState.collect { render(it) }
        }
    }

    override fun onStopListening() {
        observer?.cancel()
        observer = null
        super.onStopListening()
    }

    override fun onClick() {
        super.onClick()
        val controller = container.tunnel
        if (controller.vpnState.value.active) {
            controller.disconnect()
            return
        }
        // Sign-in and the VPN consent dialog need the app.
        if (!container.api.hasSession() || VpnService.prepare(this) != null) {
            openApp()
            return
        }
        val serverId = container.settings.current.selectedServerId
        if (!TunnelService.connect(this, serverId)) controller.connect(serverId)
    }

    @SuppressLint("StartActivityAndCollapseDeprecated")
    private fun openApp() {
        val intent = Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 0, intent, PendingIntent.FLAG_IMMUTABLE))
        } else {
            @Suppress("DEPRECATION")
            startActivityAndCollapse(intent)
        }
    }

    private fun render(state: VpnState) {
        val tile = qsTile ?: return
        tile.state = if (state.active) Tile.STATE_ACTIVE else Tile.STATE_INACTIVE
        tile.label = getString(R.string.app_name)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            tile.subtitle = getString(
                when (state.phase) {
                    Phase.CONNECTED -> R.string.state_connected
                    Phase.CONNECTING -> R.string.state_connecting
                    Phase.RECONNECTING -> R.string.state_reconnecting
                    Phase.DISCONNECTING -> R.string.state_disconnecting
                    Phase.ERROR -> R.string.state_failed
                    Phase.DISCONNECTED -> R.string.state_disconnected
                },
            )
        }
        tile.updateTile()
    }
}
