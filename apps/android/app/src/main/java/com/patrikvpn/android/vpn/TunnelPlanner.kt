package com.patrikvpn.android.vpn

import com.patrikvpn.android.data.SplitMode
import com.patrikvpn.android.data.TunnelConfig
import com.wireguard.config.Config
import com.wireguard.config.InetNetwork
import com.wireguard.config.Interface
import com.wireguard.config.Peer

/** Client-side routing choices applied on top of a server-issued configuration. */
data class RoutingOptions(
    val allowLan: Boolean,
    val blockIpv6Leaks: Boolean,
    val splitMode: SplitMode,
    val splitApps: Set<String>,
    val ownPackage: String,
)

/**
 * Turns an API-issued [TunnelConfig] plus the device's private key into a
 * WireGuard [Config] for GoBackend. Route computation mirrors the Go engine
 * (networking/engine.Routes): LAN and multicast exclusions, IPv6 leak blocking
 * and the tunnel resolver always kept inside the tunnel.
 */
object TunnelPlanner {
    const val MIN_MTU = 1280
    const val MAX_MTU = 1500
    private val ALL_V6 = IpPrefix.parse("::/0")

    fun routes(cfg: TunnelConfig, opts: RoutingOptions): List<IpPrefix> {
        val allowed = cfg.peer.allowedIps.map(IpPrefix::parse)
        val hasV6 = cfg.iface.addresses.any { IpPrefix.parse(it).isV6 }
        val exclude = buildList {
            addAll(Cidr.MULTICAST)
            if (opts.allowLan) addAll(Cidr.LAN)
        }
        val routes = Cidr.subtract(allowed, exclude).toMutableList()
        // Without IPv6 inside the tunnel, still route ::/0 into it so IPv6 traffic
        // is dropped by the tunnel instead of leaking around it.
        if (!hasV6 && opts.blockIpv6Leaks && routes.none { it.isV6 }) {
            routes += Cidr.subtract(listOf(ALL_V6), exclude)
        }
        // The resolver and health probe live in a private range: keep them in the tunnel.
        routes += serviceHosts(cfg)
        return Cidr.normalize(routes)
    }

    /** Per-app routing: Android only supports one of include/exclude at a time. */
    fun applications(opts: RoutingOptions): Pair<Set<String>, Set<String>> = when (opts.splitMode) {
        SplitMode.OFF -> emptySet<String>() to emptySet()
        // The app itself always stays inside the tunnel: its API calls and health
        // probes must not bypass the VPN.
        SplitMode.EXCLUDE -> emptySet<String>() to (opts.splitApps - opts.ownPackage)
        SplitMode.INCLUDE -> (opts.splitApps + opts.ownPackage) to emptySet()
    }

    fun buildConfig(cfg: TunnelConfig, privateKey: String, opts: RoutingOptions): Config {
        require(cfg.transport.type == "udp") { "transport ${cfg.transport.type} is not supported on Android" }
        val (included, excluded) = applications(opts)
        val iface = Interface.Builder()
            .parsePrivateKey(privateKey)
            .addAddresses(cfg.iface.addresses.map { InetNetwork.parse(it) })
            .addDnsServers(cfg.iface.dns.map { InetNetwork.parse(it).address })
            .setMtu(if (cfg.iface.mtu == 0) MIN_MTU else cfg.iface.mtu.coerceIn(MIN_MTU, MAX_MTU))
            .includeApplications(included)
            .excludeApplications(excluded)
            .build()
        val peer = Peer.Builder()
            .parsePublicKey(cfg.peer.publicKey)
            .parseEndpoint(cfg.peer.endpoint)
            .addAllowedIps(routes(cfg, opts).map { InetNetwork.parse(it.toString()) })
            .setPersistentKeepalive(cfg.peer.persistentKeepalive.coerceIn(0, 65535))
            .build()
        return Config.Builder().setInterface(iface).addPeer(peer).build()
    }

    /** Address answering the in-tunnel DNS health probe (the node resolver). */
    fun probeAddress(cfg: TunnelConfig): String? =
        cfg.health.probeIp.ifBlank { cfg.iface.dns.firstOrNull().orEmpty() }.ifBlank { null }

    private fun serviceHosts(cfg: TunnelConfig): List<IpPrefix> =
        (cfg.iface.dns + listOfNotNull(cfg.health.probeIp.ifBlank { null }))
            .mapNotNull { IpPrefix.parseAddress(it) }
            .map { IpPrefix.host(it) }
}
