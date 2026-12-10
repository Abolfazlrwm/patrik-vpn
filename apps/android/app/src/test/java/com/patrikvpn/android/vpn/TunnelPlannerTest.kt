package com.patrikvpn.android.vpn

import com.patrikvpn.android.data.SplitMode
import com.patrikvpn.android.data.TunnelConfig
import com.patrikvpn.android.data.TunnelHealth
import com.patrikvpn.android.data.TunnelInterface
import com.patrikvpn.android.data.TunnelPeer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class TunnelPlannerTest {
    private val cfg = TunnelConfig(
        configId = "c1",
        serverId = "s1",
        iface = TunnelInterface(addresses = listOf("10.64.0.2/32"), dns = listOf("10.64.0.1"), mtu = 1380),
        peer = TunnelPeer(
            publicKey = "xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=",
            endpoint = "203.0.113.1:51820",
            allowedIps = listOf("0.0.0.0/0", "::/0"),
        ),
        health = TunnelHealth(probeIp = "10.64.0.1", dnsProbeName = "health.patrik.internal"),
    )

    private fun opts(
        allowLan: Boolean = true,
        blockIpv6: Boolean = true,
        mode: SplitMode = SplitMode.OFF,
        apps: Set<String> = emptySet(),
    ) = RoutingOptions(allowLan, blockIpv6, mode, apps, "com.patrikvpn.android")

    private fun covers(routes: List<IpPrefix>, address: String): Boolean {
        val bytes = requireNotNull(IpPrefix.parseAddress(address))
        return routes.any { it.containsAddress(bytes) }
    }

    @Test
    fun allowLanKeepsTunnelResolverInsideTunnel() {
        val routes = TunnelPlanner.routes(cfg, opts(allowLan = true))
        assertTrue("internet", covers(routes, "1.1.1.1"))
        assertTrue("tunnel resolver must stay in the tunnel", covers(routes, "10.64.0.1"))
        assertFalse("other LAN addresses bypass", covers(routes, "10.64.0.9"))
        assertFalse(covers(routes, "192.168.0.1"))
        assertFalse(covers(routes, "224.0.0.251"))
        assertTrue("IPv6 internet is routed", covers(routes, "2001:4860:4860::8888"))
        assertFalse("IPv6 link-local stays local", covers(routes, "fe80::1"))
    }

    @Test
    fun blockingLanRoutesPrivateRangesIntoTunnel() {
        val routes = TunnelPlanner.routes(cfg, opts(allowLan = false))
        assertTrue(covers(routes, "192.168.0.1"))
        assertTrue(covers(routes, "10.1.2.3"))
        assertFalse("multicast never enters the tunnel", covers(routes, "239.255.255.250"))
    }

    @Test
    fun ipv6LeakProtectionAddsDefaultRouteWhenServerOmitsIt() {
        val v4only = cfg.copy(peer = cfg.peer.copy(allowedIps = listOf("0.0.0.0/0")))
        assertTrue(covers(TunnelPlanner.routes(v4only, opts(blockIpv6 = true)), "2001:db8::1"))
        assertFalse(covers(TunnelPlanner.routes(v4only, opts(blockIpv6 = false)), "2001:db8::1"))
    }

    @Test
    fun appSplitNeverLetsTheAppItselfBypass() {
        val own = "com.patrikvpn.android"
        val (inc1, exc1) = TunnelPlanner.applications(opts(mode = SplitMode.EXCLUDE, apps = setOf("org.example.bank", own)))
        assertEquals(emptySet<String>(), inc1)
        assertEquals(setOf("org.example.bank"), exc1)
        val (inc2, exc2) = TunnelPlanner.applications(opts(mode = SplitMode.INCLUDE, apps = setOf("org.example.browser")))
        assertEquals(setOf("org.example.browser", own), inc2)
        assertEquals(emptySet<String>(), exc2)
        val (inc3, exc3) = TunnelPlanner.applications(opts(mode = SplitMode.OFF, apps = setOf("x")))
        assertTrue(inc3.isEmpty() && exc3.isEmpty())
    }

    @Test
    fun probeAddressFallsBackToDns() {
        assertEquals("10.64.0.1", TunnelPlanner.probeAddress(cfg))
        assertEquals("10.64.0.1", TunnelPlanner.probeAddress(cfg.copy(health = TunnelHealth())))
    }
}
