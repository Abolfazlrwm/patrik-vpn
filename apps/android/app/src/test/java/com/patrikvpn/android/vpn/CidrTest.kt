package com.patrikvpn.android.vpn

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CidrTest {
    private fun p(text: String) = IpPrefix.parse(text)

    private fun covers(routes: List<IpPrefix>, address: String): Boolean {
        val bytes = requireNotNull(IpPrefix.parseAddress(address))
        return routes.any { it.containsAddress(bytes) }
    }

    @Test
    fun parsesAndMasksPrefixes() {
        assertEquals("10.0.0.0/8", p("10.1.2.3/8").toString())
        assertEquals("192.168.1.7/32", p("192.168.1.7").toString())
        assertEquals("fd64:0:1:0:0:0:0:0/64", p("fd64:0:1::5/64").toString())
        assertEquals("0:0:0:0:0:0:0:1/128", p("::1").toString())
        assertEquals("0:0:0:0:0:ffff:c000:201/128", p("::ffff:192.0.2.1").toString())
    }

    @Test
    fun rejectsInvalidLiteralsWithoutResolving() {
        assertNull(IpPrefix.parseAddress("example.com"))
        assertNull(IpPrefix.parseAddress("256.1.1.1"))
        assertNull(IpPrefix.parseAddress("1.2.3"))
        assertNull(IpPrefix.parseAddress("1:::2"))
        assertNull(IpPrefix.parseAddress("1:2:3:4:5:6:7:8:9"))
        assertTrue(runCatching { p("10.0.0.0/33") }.isFailure)
    }

    @Test
    fun subtractExcludesLanButKeepsInternet() {
        val routes = Cidr.subtract(listOf(p("0.0.0.0/0")), Cidr.LAN + Cidr.MULTICAST)
        assertTrue(covers(routes, "8.8.8.8"))
        assertTrue(covers(routes, "100.64.0.1"))
        assertFalse(covers(routes, "10.1.2.3"))
        assertFalse(covers(routes, "192.168.1.10"))
        assertFalse(covers(routes, "172.20.0.1"))
        assertFalse(covers(routes, "224.0.0.251"))
        assertFalse(covers(routes, "255.255.255.255"))
        // Minimal: no route is contained in another.
        for (a in routes) for (b in routes) if (a != b) assertFalse("$a contains $b", a.contains(b))
    }

    @Test
    fun normalizeMergesSiblingsAndDropsContained() {
        val merged = Cidr.normalize(listOf(p("10.0.0.0/9"), p("10.128.0.0/9"), p("10.64.0.0/24")))
        assertEquals(listOf(p("10.0.0.0/8")), merged)
    }

    @Test
    fun subtractingEverythingLeavesNothing() {
        assertTrue(Cidr.subtract(listOf(p("10.0.0.0/8")), listOf(p("0.0.0.0/0"))).isEmpty())
        // Families never interact.
        assertEquals(listOf(p("::/0")), Cidr.subtract(listOf(p("::/0")), listOf(p("0.0.0.0/0"))))
    }
}
