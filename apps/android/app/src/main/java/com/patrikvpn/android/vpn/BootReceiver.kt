package com.patrikvpn.android.vpn

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.net.VpnService
import com.patrikvpn.android.PatrikApp

/**
 * Restores the VPN after a reboot (when "Connect on start-up" is enabled) or an
 * app update (when it was connected). System "Always-on VPN" is handled by
 * GoBackend's always-on callback instead.
 */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val container = (context.applicationContext as PatrikApp).container
        val settings = container.settings.current
        val wanted = when (intent.action) {
            Intent.ACTION_BOOT_COMPLETED -> settings.autoConnectOnBoot
            Intent.ACTION_MY_PACKAGE_REPLACED -> settings.wantConnected
            else -> false
        }
        if (!wanted || !container.api.hasSession() || VpnService.prepare(context) != null) return
        if (!TunnelService.restore(context)) container.tunnel.restore()
    }
}
