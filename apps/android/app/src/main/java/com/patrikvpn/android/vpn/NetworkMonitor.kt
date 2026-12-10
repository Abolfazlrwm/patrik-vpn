package com.patrikvpn.android.vpn

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest

/**
 * Watches the physical (non-VPN) networks. Reports availability changes
 * (airplane mode, Wi-Fi/cellular hand-over) so the controller can pause
 * reconnection attempts while offline and re-check the tunnel after a switch.
 */
class NetworkMonitor(
    context: Context,
    private val onChange: (available: Boolean, switched: Boolean) -> Unit,
) {
    private val connectivity = context.getSystemService(ConnectivityManager::class.java)
    private val networks = LinkedHashSet<Network>()
    private var registered = false
    private var seeded = true

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            val switched: Boolean
            synchronized(networks) {
                switched = networks.isNotEmpty() && network !in networks
                networks.add(network)
                seeded = false
            }
            onChange(true, switched)
        }

        override fun onLost(network: Network) {
            val available: Boolean
            synchronized(networks) {
                networks.remove(network)
                available = networks.isNotEmpty()
                seeded = false
            }
            onChange(available, available)
        }
    }

    /** Before the first callback arrives, assume connectivity rather than blocking reconnects. */
    val available: Boolean
        get() = synchronized(networks) { seeded || networks.isNotEmpty() }

    @Synchronized
    fun start() {
        if (registered) return
        val request = NetworkRequest.Builder()
            .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
        synchronized(networks) {
            networks.clear()
            seeded = true
        }
        connectivity.registerNetworkCallback(request, callback)
        registered = true
    }

    @Synchronized
    fun stop() {
        if (!registered) return
        try {
            connectivity.unregisterNetworkCallback(callback)
        } catch (e: IllegalArgumentException) {
            // Already unregistered.
        }
        registered = false
    }

    /** Describes the current underlying network for diagnostics. */
    // allNetworks is deprecated without a synchronous replacement; fine for a one-off report.
    @Suppress("DEPRECATION")
    fun describe(): String {
        val caps = connectivity.allNetworks
            .mapNotNull { connectivity.getNetworkCapabilities(it) }
            .filter { !it.hasTransport(NetworkCapabilities.TRANSPORT_VPN) && it.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) }
        if (caps.isEmpty()) return "none"
        return caps.joinToString(", ") { c ->
            val kind = when {
                c.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
                c.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "cellular"
                c.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> "ethernet"
                else -> "other"
            }
            val metered = if (c.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)) "unmetered" else "metered"
            val validated = if (c.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)) "validated" else "not validated"
            "$kind ($metered, $validated)"
        }
    }
}
