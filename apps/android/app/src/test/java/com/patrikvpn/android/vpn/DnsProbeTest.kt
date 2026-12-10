package com.patrikvpn.android.vpn

import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import java.net.InetSocketAddress
import kotlin.concurrent.thread
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DnsProbeTest {
    /** Answers the first query with [rcode] and, when 0, one A record 10.64.0.1. */
    private fun fakeResolver(rcode: Int, extraJunkFirst: Boolean = false): DatagramSocket {
        val socket = DatagramSocket(InetSocketAddress(InetAddress.getLoopbackAddress(), 0))
        thread(isDaemon = true) {
            val buf = ByteArray(512)
            val packet = DatagramPacket(buf, buf.size)
            socket.receive(packet)
            val query = buf.copyOf(packet.length)
            if (extraJunkFirst) {
                // A datagram with the wrong ID must be ignored by the client.
                val junk = query.copyOf()
                junk[0] = (junk[0].toInt() xor 0xff).toByte()
                socket.send(DatagramPacket(junk, junk.size, packet.socketAddress))
            }
            val answer = java.io.ByteArrayOutputStream()
            answer.write(query, 0, 2)
            answer.write(0x81)
            answer.write(0x80 or rcode)
            answer.write(byteArrayOf(0, 1, 0, if (rcode == 0) 1 else 0, 0, 0, 0, 0))
            answer.write(query, 12, query.size - 12)
            if (rcode == 0) {
                answer.write(byteArrayOf(0xc0.toByte(), 0x0c, 0, 1, 0, 1, 0, 0, 0, 30, 0, 4, 10, 64, 0, 1))
            }
            val bytes = answer.toByteArray()
            socket.send(DatagramPacket(bytes, bytes.size, packet.socketAddress))
        }
        return socket
    }

    @Test
    fun resolvesThroughResolver() {
        fakeResolver(0, extraJunkFirst = true).use { server ->
            val result = DnsProbe.query(InetAddress.getLoopbackAddress(), "health.patrik.internal", 2_000, server.localPort)
            assertTrue(result.error ?: "", result.ok)
            assertEquals(0, result.rcode)
            assertEquals("10.64.0.1", result.addresses.single().hostAddress)
        }
    }

    @Test
    fun nxdomainIsNotHealthy() {
        fakeResolver(3).use { server ->
            val result = DnsProbe.query(InetAddress.getLoopbackAddress(), "health.patrik.internal", 2_000, server.localPort)
            assertFalse(result.ok)
            assertEquals(3, result.rcode)
        }
    }

    @Test
    fun timeoutIsReported() {
        DatagramSocket(InetSocketAddress(InetAddress.getLoopbackAddress(), 0)).use { silent ->
            val result = DnsProbe.query(InetAddress.getLoopbackAddress(), "health.patrik.internal", 300, silent.localPort)
            assertFalse(result.ok)
        }
    }

    @Test
    fun rejectsMalformedAndUnrelatedPackets() {
        val query = DnsProbe.buildQuery(0x1234, "a.b", DnsProbe.TYPE_A)
        assertNull(DnsProbe.parseResponse(0x1234, query, query.size)) // not a response (QR=0)
        assertNull(DnsProbe.parseResponse(0x4321, query, query.size))
        assertNull(DnsProbe.parseResponse(0x1234, ByteArray(5), 5))
    }
}
