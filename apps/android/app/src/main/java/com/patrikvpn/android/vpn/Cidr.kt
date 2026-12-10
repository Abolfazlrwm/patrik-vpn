package com.patrikvpn.android.vpn

/**
 * IP prefix arithmetic used to compute the routes placed into the tunnel
 * (a Kotlin port of networking/cidr in the Go engine, so every platform routes
 * identically). Pure JVM code: no DNS lookups, unit-testable off-device.
 */
class IpPrefix private constructor(private val bytes: ByteArray, val bits: Int) : Comparable<IpPrefix> {
    val isV6: Boolean get() = bytes.size == 16
    private val bitLength: Int get() = bytes.size * 8

    /** True if [other] lies entirely inside this prefix. */
    fun contains(other: IpPrefix): Boolean =
        other.bytes.size == bytes.size && other.bits >= bits && samePrefix(bytes, other.bytes, bits)

    /** True if the host address [address] lies inside this prefix. */
    fun containsAddress(address: ByteArray): Boolean = address.size == bytes.size && samePrefix(bytes, address, bits)

    internal fun split(): Pair<IpPrefix, IpPrefix> {
        require(bits < bitLength) { "cannot split a host prefix" }
        val next = bits + 1
        val hi = bytes.copyOf()
        hi[bits / 8] = (hi[bits / 8].toInt() or (0x80 ushr (bits % 8))).toByte()
        return IpPrefix(bytes.copyOf(), next) to IpPrefix(hi, next)
    }

    internal fun parentOrNull(): IpPrefix? = if (bits == 0) null else of(bytes, bits - 1)

    override fun compareTo(other: IpPrefix): Int {
        if (bytes.size != other.bytes.size) return bytes.size - other.bytes.size
        for (i in bytes.indices) {
            val c = (bytes[i].toInt() and 0xff) - (other.bytes[i].toInt() and 0xff)
            if (c != 0) return c
        }
        return bits - other.bits
    }

    override fun equals(other: Any?): Boolean =
        other is IpPrefix && other.bits == bits && other.bytes.contentEquals(bytes)

    override fun hashCode(): Int = 31 * bytes.contentHashCode() + bits

    override fun toString(): String = formatAddress(bytes) + "/" + bits

    companion object {
        fun of(address: ByteArray, bits: Int): IpPrefix {
            require(address.size == 4 || address.size == 16) { "invalid address length" }
            require(bits in 0..address.size * 8) { "invalid prefix length" }
            return IpPrefix(mask(address, bits), bits)
        }

        /** Parses "a.b.c.d/n", "x::y/n" or a bare address (host prefix). */
        fun parse(text: String): IpPrefix {
            val trimmed = text.trim()
            val slash = trimmed.indexOf('/')
            val addressText = if (slash >= 0) trimmed.substring(0, slash) else trimmed
            val address = parseAddress(addressText) ?: throw IllegalArgumentException("invalid IP address: $text")
            val bits = if (slash >= 0) {
                trimmed.substring(slash + 1).toIntOrNull() ?: throw IllegalArgumentException("invalid prefix length: $text")
            } else {
                address.size * 8
            }
            if (bits !in 0..address.size * 8) throw IllegalArgumentException("invalid prefix length: $text")
            return of(address, bits)
        }

        fun host(address: ByteArray): IpPrefix = of(address, address.size * 8)

        /** Parses a numeric IPv4/IPv6 literal without ever resolving names. */
        fun parseAddress(text: String): ByteArray? = if (text.contains(':')) parseV6(text) else parseV4(text)

        private fun parseV4(text: String): ByteArray? {
            val parts = text.split('.')
            if (parts.size != 4) return null
            val out = ByteArray(4)
            for ((i, part) in parts.withIndex()) {
                if (part.isEmpty() || part.length > 3 || !part.all { it in '0'..'9' }) return null
                val value = part.toInt()
                if (value > 255) return null
                out[i] = value.toByte()
            }
            return out
        }

        private fun parseV6(input: String): ByteArray? {
            var text = input.substringBefore('%')
            var embeddedV4: ByteArray? = null
            val lastColon = text.lastIndexOf(':')
            if (lastColon >= 0 && text.substring(lastColon + 1).contains('.')) {
                embeddedV4 = parseV4(text.substring(lastColon + 1)) ?: return null
                text = text.substring(0, lastColon + 1) + "0:0"
            }
            val doubleColon = text.indexOf("::")
            if (doubleColon != text.lastIndexOf("::")) return null
            val groups: List<String> = if (doubleColon >= 0) {
                val head = text.substring(0, doubleColon).split(':').filter { it.isNotEmpty() }
                val tail = text.substring(doubleColon + 2).split(':').filter { it.isNotEmpty() }
                if (head.size + tail.size > 7) return null
                head + List(8 - head.size - tail.size) { "0" } + tail
            } else {
                text.split(':')
            }
            if (groups.size != 8) return null
            val out = ByteArray(16)
            for ((i, group) in groups.withIndex()) {
                if (group.isEmpty() || group.length > 4) return null
                val value = group.toIntOrNull(16) ?: return null
                out[2 * i] = (value shr 8).toByte()
                out[2 * i + 1] = value.toByte()
            }
            embeddedV4?.copyInto(out, destinationOffset = 12)
            return out
        }

        private fun formatAddress(bytes: ByteArray): String = if (bytes.size == 4) {
            bytes.joinToString(".") { (it.toInt() and 0xff).toString() }
        } else {
            (0 until 8).joinToString(":") {
                Integer.toHexString(((bytes[2 * it].toInt() and 0xff) shl 8) or (bytes[2 * it + 1].toInt() and 0xff))
            }
        }

        private fun mask(address: ByteArray, bits: Int): ByteArray {
            val out = address.copyOf()
            for (i in out.indices) {
                val keep = (bits - i * 8).coerceIn(0, 8)
                out[i] = (out[i].toInt() and (0xff shl (8 - keep))).toByte()
            }
            return out
        }

        private fun samePrefix(a: ByteArray, b: ByteArray, bits: Int): Boolean {
            val full = bits / 8
            for (i in 0 until full) if (a[i] != b[i]) return false
            val rest = bits % 8
            if (rest == 0) return true
            val m = 0xff shl (8 - rest) and 0xff
            return (a[full].toInt() and m) == (b[full].toInt() and m)
        }
    }
}

object Cidr {
    /** Private and link-local ranges excluded when LAN access is allowed. */
    val LAN: List<IpPrefix> = listOf(
        "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fe80::/10", "fc00::/7",
    ).map(IpPrefix::parse)

    /** Ranges that never belong in a tunnel. */
    val MULTICAST: List<IpPrefix> = listOf("224.0.0.0/4", "255.255.255.255/32", "ff00::/8").map(IpPrefix::parse)

    /** Minimal set of prefixes covering include minus exclude. */
    fun subtract(include: List<IpPrefix>, exclude: List<IpPrefix>): List<IpPrefix> =
        normalize(include.flatMap { subtractOne(it, exclude) })

    private fun subtractOne(p: IpPrefix, exclude: List<IpPrefix>): List<IpPrefix> {
        var overlaps = false
        for (ex in exclude) {
            if (ex.isV6 != p.isV6) continue
            if (ex.contains(p)) return emptyList()
            if (p.contains(ex)) overlaps = true
        }
        if (!overlaps) return listOf(p)
        val (lo, hi) = p.split()
        return subtractOne(lo, exclude) + subtractOne(hi, exclude)
    }

    /** Sorts, drops prefixes contained in others and merges sibling pairs. */
    fun normalize(input: List<IpPrefix>): List<IpPrefix> {
        var current = input.distinct()
        var changed = true
        while (changed) {
            changed = false
            val sorted = current.sorted()
            val out = ArrayList<IpPrefix>(sorted.size)
            for (p in sorted) {
                val last = out.lastOrNull()
                if (last != null && last.contains(p)) {
                    if (last != p) changed = true
                    continue
                }
                if (last != null && last.bits == p.bits && last.isV6 == p.isV6) {
                    val parent = last.parentOrNull()
                    if (parent != null && parent.contains(last) && parent.contains(p) && parent.split().first == last) {
                        out[out.size - 1] = parent
                        changed = true
                        continue
                    }
                }
                out.add(p)
            }
            current = out
        }
        return current
    }
}
