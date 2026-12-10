package com.patrikvpn.android.data

import java.io.IOException
import java.net.InetSocketAddress
import java.net.Socket
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/** Client-measured TCP connect latency to a server's ping target. */
data class Latency(val rttMs: Double?, val failed: Boolean, val measuredAt: Long)

/** Server catalogue, client-side latency measurement and server-side scoring. */
class ServerRepository(private val api: ApiClient) {
    private val serversState = MutableStateFlow<List<Server>>(emptyList())
    private val latencyState = MutableStateFlow<Map<String, Latency>>(emptyMap())
    private val mutex = Mutex()
    private var fetchedAt = 0L

    val servers: StateFlow<List<Server>> = serversState.asStateFlow()
    val latency: StateFlow<Map<String, Latency>> = latencyState.asStateFlow()

    suspend fun refresh(force: Boolean = false): List<Server> = mutex.withLock {
        val now = System.currentTimeMillis()
        if (!force && serversState.value.isNotEmpty() && now - fetchedAt < CACHE_MS) {
            return@withLock serversState.value
        }
        val list = api.servers()
        serversState.value = list
        fetchedAt = now
        list
    }

    /** Measures every online server in parallel (TCP connect, bounded timeout). */
    suspend fun measure(servers: List<Server>): Map<String, Latency> = coroutineScope {
        val results = servers
            .filter { it.online && it.ping != null }
            .map { server ->
                async(Dispatchers.IO) {
                    val target = requireNotNull(server.ping)
                    server.id to tcpPing(target.host, target.port, PING_TIMEOUT_MS)
                }
            }
            .awaitAll()
            .toMap()
        latencyState.value = latencyState.value + results
        results
    }

    fun latencyIsFresh(now: Long = System.currentTimeMillis()): Boolean =
        latencyState.value.isNotEmpty() && latencyState.value.values.all { now - it.measuredAt < LATENCY_TTL_MS }

    /** Server-side ranking (latency, load, stability, plan) for the client's measurements. */
    suspend fun rank(protocol: String): List<ScoreBreakdown> {
        val samples = latencyState.value.map { (id, l) -> LatencySample(id, l.rttMs, l.failed) }
        return api.recommend(RecommendRequest(protocol = protocol, latencies = samples))
    }

    companion object {
        private const val CACHE_MS = 60_000L
        private const val LATENCY_TTL_MS = 5 * 60_000L
        private const val PING_TIMEOUT_MS = 1_500

        fun tcpPing(host: String, port: Int, timeoutMs: Int): Latency {
            val started = System.nanoTime()
            return try {
                Socket().use { it.connect(InetSocketAddress(host, port), timeoutMs) }
                Latency((System.nanoTime() - started) / 1_000_000.0, false, System.currentTimeMillis())
            } catch (e: IOException) {
                Latency(null, true, System.currentTimeMillis())
            } catch (e: IllegalArgumentException) {
                Latency(null, true, System.currentTimeMillis())
            }
        }
    }
}
