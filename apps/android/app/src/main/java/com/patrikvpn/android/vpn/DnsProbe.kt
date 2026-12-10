package com.patrikvpn.android.vpn

import java.io.IOException
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import java.net.InetSocketAddress
import java.security.SecureRandom

/** Outcome of one DNS query. */
data class DnsResult(
    val ok: Boolean,
    val rcode: Int = -1,
    val addresses: List<InetAddress> = emptyList(),
    val rttMs: Long = 0,
    val error: String? = null,
)

/**
 * Minimal RFC 1035 client used to prove end-to-end connectivity through the
 * tunnel: the node's in-tunnel resolver must answer the health name. A
 * WireGuard handshake alone does not show that routing and DNS work.
 */
object DnsProbe {
    const val TYPE_A = 1
    const val TYPE_AAAA = 28
    private val random = SecureRandom()

    fun query(server: InetAddress, name: String, timeoutMs: Int, port: Int = 53, type: Int = TYPE_A): DnsResult {
        val id = random.nextInt(0x10000)
        val request = buildQuery(id, name, type)
        val started = System.nanoTime()
        return try {
            DatagramSocket().use { socket ->
                socket.soTimeout = timeoutMs
                socket.send(DatagramPacket(request, request.size, InetSocketAddress(server, port)))
                val buffer = ByteArray(1500)
                val deadline = started + timeoutMs * 1_000_000L
                var result: DnsResult? = null
                // Unrelated datagrams are skipped; receive() throws on timeout.
                while (result == null && System.nanoTime() < deadline) {
                    val packet = DatagramPacket(buffer, buffer.size)
                    socket.receive(packet)
                    result = parseResponse(id, buffer, packet.length)
                        ?.copy(rttMs = (System.nanoTime() - started) / 1_000_000)
                }
                result ?: DnsResult(false, error = "timeout")
            }
        } catch (e: IOException) {
            DnsResult(false, error = e.javaClass.simpleName)
        }
    }

    fun buildQuery(id: Int, name: String, type: Int): ByteArray {
        val out = java.io.ByteArrayOutputStream()
        out.write(id shr 8 and 0xff)
        out.write(id and 0xff)
        out.write(0x01) // RD
        out.write(0x00)
        out.write(0x00)
        out.write(0x01) // QDCOUNT = 1
        repeat(6) { out.write(0x00) } // AN/NS/AR = 0
        for (label in name.trimEnd('.').split('.')) {
            val bytes = label.toByteArray(Charsets.US_ASCII)
            require(bytes.isNotEmpty() && bytes.size <= 63) { "invalid DNS label in $name" }
            out.write(bytes.size)
            out.write(bytes)
        }
        out.write(0x00)
        out.write(type shr 8 and 0xff)
        out.write(type and 0xff)
        out.write(0x00)
        out.write(0x01) // class IN
        return out.toByteArray()
    }

    /** Parses a response to query [id]; returns null for unrelated or malformed packets. */
    fun parseResponse(id: Int, data: ByteArray, length: Int): DnsResult? {
        if (length < 12) return null
        fun u16(at: Int): Int = ((data[at].toInt() and 0xff) shl 8) or (data[at + 1].toInt() and 0xff)
        if (u16(0) != id) return null
        val flags = u16(2)
        if (flags and 0x8000 == 0) return null // not a response
        val rcode = flags and 0x000f
        val questions = u16(4)
        val answers = u16(6)
        var pos = 12
        repeat(questions) {
            pos = skipName(data, pos, length) ?: return null
            pos += 4
        }
        val addresses = ArrayList<InetAddress>()
        repeat(answers) {
            pos = skipName(data, pos, length) ?: return null
            if (pos + 10 > length) return null
            val type = u16(pos)
            val rdLength = u16(pos + 8)
            pos += 10
            if (pos + rdLength > length) return null
            if ((type == TYPE_A && rdLength == 4) || (type == TYPE_AAAA && rdLength == 16)) {
                addresses += InetAddress.getByAddress(data.copyOfRange(pos, pos + rdLength))
            }
            pos += rdLength
        }
        return DnsResult(ok = rcode == 0 && addresses.isNotEmpty(), rcode = rcode, addresses = addresses)
    }

    private fun skipName(data: ByteArray, start: Int, length: Int): Int? {
        var pos = start
        while (pos < length) {
            val len = data[pos].toInt() and 0xff
            when {
                len == 0 -> return pos + 1
                len and 0xc0 == 0xc0 -> return if (pos + 2 <= length) pos + 2 else null
                else -> pos += len + 1
            }
        }
        return null
    }
}
