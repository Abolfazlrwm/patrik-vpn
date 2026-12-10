package com.patrikvpn.android

import android.app.Application
import com.patrikvpn.android.vpn.Notifications
import com.patrikvpn.android.vpn.TunnelService
import com.wireguard.android.backend.GoBackend

class PatrikApp : Application() {
    lateinit var container: AppContainer
        private set

    override fun onCreate() {
        super.onCreate()
        container = AppContainer(this)
        Notifications.createChannels(this)
        // The system started our VPN service for "Always-on VPN" (boot, or after the
        // process was killed): bring the tunnel back with the cached plan.
        GoBackend.setAlwaysOnCallback {
            if (!TunnelService.restore(this)) container.tunnel.restore()
        }
    }
}
