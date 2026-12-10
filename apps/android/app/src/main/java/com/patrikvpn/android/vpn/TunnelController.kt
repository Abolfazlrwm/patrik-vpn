package com.patrikvpn.android.vpn

import android.content.Context
import android.net.VpnService
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import com.patrikvpn.android.data.ApiClient
import com.patrikvpn.android.data.ApiException
import com.patrikvpn.android.data.ConfigRequest
import com.patrikvpn.android.data.DeviceStatusReport
import com.patrikvpn.android.data.SecureStore
import com.patrikvpn.android.data.ServerRepository
import com.patrikvpn.android.data.SessionRepository
import com.patrikvpn.android.data.SessionState
import com.patrikvpn.android.data.SettingsStore
import com.patrikvpn.android.data.SplitMode
import com.patrikvpn.android.data.TunnelConfig
import com.wireguard.android.backend.BackendException
import com.wireguard.android.backend.GoBackend
import com.wireguard.android.backend.Tunnel
import com.wireguard.crypto.Key
import java.net.InetAddress
import kotlin.coroutines.cancellation.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json

enum class Phase { DISCONNECTED, CONNECTING, CONNECTED, RECONNECTING, DISCONNECTING, ERROR }

data class ActiveServer(
    val id: String,
    val name: String,
    val countryCode: String,
    val city: String,
    val endpoint: String,
    val protocol: String,
)

/** Local counters from wireguard-go (not server-reported). Rates are bytes per second. */
data class TrafficStats(
    val rxBytes: Long = 0,
    val txBytes: Long = 0,
    val rxRate: Long = 0,
    val txRate: Long = 0,
    val lastHandshakeAt: Long = 0,
    val connectedAt: Long = 0,
)

data class VpnError(val code: String, val message: String = "") {
    val retryable: Boolean get() = code in RETRYABLE

    companion object {
        private val RETRYABLE = setOf(
            "network_error", "http_error", "rate_limited", "handshake_timeout", "all_servers_failed",
            "server_unavailable", "server_full", "server_maintenance", "tunnel_start_failed",
            "no_server_available", "connection_lost",
        )
    }
}

data class TunnelDetails(
    val addresses: List<String>,
    val dns: List<String>,
    val mtu: Int,
    val routes: Int,
    val endpoint: String,
    val splitMode: SplitMode,
    val splitApps: Int,
)

data class VpnState(
    val phase: Phase = Phase.DISCONNECTED,
    val server: ActiveServer? = null,
    val stats: TrafficStats = TrafficStats(),
    val error: VpnError? = null,
    /** 1-based index of the server being tried and the number of candidates. */
    val attempt: Int = 0,
    val candidates: Int = 0,
    val retryInSeconds: Int = 0,
    val networkAvailable: Boolean = true,
    val details: TunnelDetails? = null,
    /** Client-measured TCP latency to the server before connecting. */
    val latencyMs: Double? = null,
) {
    val active: Boolean get() = phase == Phase.CONNECTING || phase == Phase.CONNECTED || phase == Phase.RECONNECTING
}

/**
 * Connection engine for Android, built on the official WireGuard GoBackend
 * (wireguard-go + VpnService).
 *
 * - Reports CONNECTED only after a WireGuard handshake *and* an answer from the
 *   node's in-tunnel resolver (routing and DNS proven end to end).
 * - Fetches up to [MAX_CANDIDATES] configurations up front (best-scored first)
 *   so failover works without reaching the API, including under the system
 *   "Block connections without VPN" lockdown.
 * - Supervises the tunnel: handshake age, idle-time DNS probes, network
 *   hand-over checks, automatic failover and bounded reconnection backoff.
 * - Never fights another VPN: if the permission is revoked or another app takes
 *   over, it stops and reports it.
 */
class TunnelController(
    context: Context,
    private val api: ApiClient,
    private val session: SessionRepository,
    private val servers: ServerRepository,
    private val settings: SettingsStore,
    private val store: SecureStore,
    private val json: Json,
    private val appVersion: String,
) {
    private val appContext = context.applicationContext
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val backend: GoBackend by lazy { GoBackend(appContext) }
    private val power = appContext.getSystemService(PowerManager::class.java)
    private val planSerializer = ListSerializer(TunnelConfig.serializer())
    private val control = Mutex()
    private val state = MutableStateFlow(VpnState())

    private var sessionJob: Job? = null
    private var plan: List<TunnelConfig> = emptyList()

    @Volatile private var active: TunnelConfig? = null
    @Volatile private var expectingUp = false
    @Volatile private var inTransition = false
    @Volatile private var probeRequested = false

    val vpnState: StateFlow<VpnState> = state.asStateFlow()
    val activeConfig: TunnelConfig? get() = active

    private val tunnel = object : Tunnel {
        override fun getName(): String = TUNNEL_NAME

        override fun onStateChange(newState: Tunnel.State) {
            // DOWN that we did not request: permission revoked or another VPN took over.
            if (newState == Tunnel.State.DOWN && expectingUp && !inTransition) {
                scope.launch { onRevoked() }
            }
        }
    }

    private val network = NetworkMonitor(appContext) { available, switched ->
        state.update { it.copy(networkAvailable = available) }
        if (available && switched && state.value.phase == Phase.CONNECTED) probeRequested = true
    }

    fun connect(serverId: String?) = launchSession { runSession(serverId, preferCache = false) }

    /** Restores the connection after boot, process death or an Always-on VPN start. */
    fun restore() {
        if (state.value.active) return
        launchSession { runSession(settings.current.selectedServerId, preferCache = true) }
    }

    fun disconnect() {
        scope.launch { stop(userInitiated = true) }
    }

    fun requestHealthCheck() {
        probeRequested = true
    }

    fun backendVersion(): String = runCatching { backend.version }.getOrDefault("unknown")

    /** System Always-on VPN and lockdown status (only readable while our VPN service runs). */
    suspend fun systemKillSwitch(): Pair<Boolean?, Boolean?> = withContext(Dispatchers.IO) {
        runCatching { backend.isAlwaysOn }.getOrNull() to runCatching { backend.isLockdownEnabled }.getOrNull()
    }

    /** Runs the in-tunnel DNS probe once (diagnostics). */
    suspend fun probeNow(): DnsResult? {
        val cfg = active ?: return null
        val host = probeHost(cfg) ?: return null
        if (cfg.health.dnsProbeName.isBlank()) return null
        return probe(host, cfg.health.dnsProbeName, 2_000)
    }

    fun underlyingNetwork(): String = network.describe()

    // ---- Session lifecycle ----------------------------------------------

    private fun launchSession(block: suspend CoroutineScope.() -> Unit) {
        scope.launch {
            control.withLock {
                sessionJob?.cancelAndJoin()
                sessionJob = scope.launch(block = block)
            }
        }
    }

    private suspend fun runSession(serverId: String?, preferCache: Boolean) {
        settings.update { it.copy(wantConnected = true) }
        network.start()
        var attempt = 0
        var phase = Phase.CONNECTING
        while (currentCoroutineContext().isActive) {
            state.update { it.copy(phase = phase, error = null, retryInSeconds = 0, networkAvailable = network.available) }
            val error = connectOnce(serverId, preferCache && attempt == 0, phase)
            if (error == null) {
                attempt = 0
                if (!superviseUntilLost()) return
                phase = Phase.RECONNECTING
                continue
            }
            bringDown()
            if (!error.retryable || !settings.current.autoReconnect || attempt >= MAX_RETRIES) {
                finish(error)
                return
            }
            attempt++
            val wait = BACKOFF_SECONDS[minOf(attempt - 1, BACKOFF_SECONDS.lastIndex)]
            state.update { it.copy(phase = Phase.RECONNECTING, error = error, retryInSeconds = wait, attempt = 0, candidates = 0) }
            while (!network.available) delay(1_000)
            for (left in wait downTo 1) {
                state.update { it.copy(retryInSeconds = left) }
                delay(1_000)
            }
            phase = Phase.RECONNECTING
        }
    }

    /** Final failure: tunnel down, error shown, no automatic restore. */
    private fun finish(error: VpnError) {
        network.stop()
        settings.update { it.copy(wantConnected = false) }
        state.update {
            it.copy(phase = Phase.ERROR, error = error, attempt = 0, candidates = 0, retryInSeconds = 0, details = null)
        }
        report("error", errorCode = error.code)
    }

    private suspend fun connectOnce(serverId: String?, preferCache: Boolean, phase: Phase): VpnError? {
        if (VpnService.prepare(appContext) != null) return VpnError("vpn_permission_required")
        val candidates = try {
            obtainPlan(serverId, preferCache)
        } catch (e: ApiException) {
            return e.toVpnError()
        }
        val key = session.storedPrivateKey() ?: return VpnError("device_key_missing")
        var last: VpnError? = null
        for ((index, cfg) in candidates.withIndex()) {
            state.update { it.copy(phase = phase, server = cfg.toActiveServer(), attempt = index + 1, candidates = candidates.size) }
            val error = bringUp(cfg, key) ?: run {
                plan = candidates
                onConnected(cfg)
                return null
            }
            if (!error.retryable && error.code != "invalid_configuration") return error
            last = error
        }
        return if (candidates.size > 1) VpnError("all_servers_failed", last?.message.orEmpty()) else last
    }

    /**
     * Supervises a connected tunnel. Returns true when the connection was lost
     * and could not be recovered with the cached candidates (a fresh plan is
     * needed), false when the session ended.
     */
    private suspend fun superviseUntilLost(): Boolean {
        var cfg = active ?: return true
        var peer = Key.fromBase64(cfg.peer.publicKey)
        var lastRx = -1L
        var lastTx = -1L
        var lastSample = SystemClock.elapsedRealtime()
        var lastRxChange = lastSample
        var nextProbeAt = lastSample + PROBE_INTERVAL_MS
        var probeFailures = 0
        while (currentCoroutineContext().isActive) {
            delay(if (power.isInteractive) 1_000L else 5_000L)
            val stats = try {
                backend.getStatistics(tunnel)
            } catch (e: Exception) {
                null
            } ?: continue
            val now = SystemClock.elapsedRealtime()
            val rx = stats.totalRx()
            val tx = stats.totalTx()
            val elapsed = (now - lastSample).coerceAtLeast(1)
            val rxRate = if (lastRx < 0) 0 else (rx - lastRx).coerceAtLeast(0) * 1000 / elapsed
            val txRate = if (lastTx < 0) 0 else (tx - lastTx).coerceAtLeast(0) * 1000 / elapsed
            if (rx != lastRx) lastRxChange = now
            lastRx = rx
            lastTx = tx
            lastSample = now
            val handshake = stats.peer(peer)?.latestHandshakeEpochMillis() ?: 0L
            state.update {
                it.copy(
                    stats = it.stats.copy(rxBytes = rx, txBytes = tx, rxRate = rxRate, txRate = txRate, lastHandshakeAt = handshake),
                    networkAvailable = network.available,
                )
            }
            // Offline (e.g. airplane mode): nothing to repair; wireguard-go resumes on its own.
            if (!network.available) continue

            val handshakeAge = if (handshake > 0) System.currentTimeMillis() - handshake else Long.MAX_VALUE
            var lost = handshakeAge > STALE_HANDSHAKE_MS
            val idle = now - lastRxChange > IDLE_BEFORE_PROBE_MS
            if (!lost && (probeRequested || (idle && now >= nextProbeAt))) {
                probeRequested = false
                val host = probeHost(cfg)
                if (host != null && cfg.health.dnsProbeName.isNotBlank()) {
                    val ok = probe(host, cfg.health.dnsProbeName, 2_000).ok || probe(host, cfg.health.dnsProbeName, 2_000).ok
                    probeFailures = if (ok) 0 else probeFailures + 1
                    lost = probeFailures >= 2
                    nextProbeAt = now + if (ok) PROBE_INTERVAL_MS else 5_000L
                } else {
                    nextProbeAt = now + PROBE_INTERVAL_MS
                }
            }
            if (!lost) continue

            report("error", serverId = cfg.serverId, errorCode = "connection_lost")
            if (!settings.current.autoReconnect) {
                bringDown()
                finish(VpnError("connection_lost"))
                return false
            }
            state.update { it.copy(phase = Phase.RECONNECTING) }
            val recovered = failoverWithinPlan(cfg)
            if (recovered == null) {
                bringDown()
                return true
            }
            cfg = recovered
            peer = Key.fromBase64(cfg.peer.publicKey)
            lastRx = -1L
            lastTx = -1L
            lastSample = SystemClock.elapsedRealtime()
            lastRxChange = lastSample
            nextProbeAt = lastSample + PROBE_INTERVAL_MS
            probeFailures = 0
        }
        return false
    }

    /** Retries the current server, then the other cached candidates. */
    private suspend fun failoverWithinPlan(current: TunnelConfig): TunnelConfig? {
        val key = session.storedPrivateKey() ?: return null
        val order = listOf(current) + plan.filter { it.configId != current.configId }
        for ((index, cfg) in order.withIndex()) {
            state.update { it.copy(phase = Phase.RECONNECTING, server = cfg.toActiveServer(), attempt = index + 1, candidates = order.size) }
            val error = bringUp(cfg, key) ?: run {
                onConnected(cfg)
                return cfg
            }
            if (!error.retryable && error.code != "invalid_configuration") return null
        }
        return null
    }

    private suspend fun bringUp(cfg: TunnelConfig, privateKey: String): VpnError? {
        val config = try {
            TunnelPlanner.buildConfig(cfg, privateKey, routingOptions())
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            return VpnError("invalid_configuration", e.message.orEmpty())
        }
        expectingUp = true
        inTransition = true
        try {
            withContext(Dispatchers.IO) { backend.setState(tunnel, Tunnel.State.UP, config) }
        } catch (e: CancellationException) {
            throw e
        } catch (e: BackendException) {
            return e.toVpnError()
        } catch (e: Exception) {
            return VpnError("tunnel_start_failed", e.message ?: e.javaClass.simpleName)
        } finally {
            inTransition = false
        }
        active = cfg
        return if (verify(cfg)) null else VpnError("handshake_timeout")
    }

    /**
     * A valid WireGuard session first, then an answer from the in-tunnel resolver.
     *
     * "Valid" means a handshake within the last [SESSION_VALID_MS]: re-applying an
     * identical configuration is a no-op in GoBackend, so a retry of the same server
     * must wait for a *new* handshake instead of trusting the stale one.
     */
    private suspend fun verify(cfg: TunnelConfig): Boolean {
        val peer = Key.fromBase64(cfg.peer.publicKey)
        val host = probeHost(cfg)
        val name = cfg.health.dnsProbeName
        val deadline = SystemClock.elapsedRealtime() + HANDSHAKE_TIMEOUT_MS
        while (!sessionValid(peer)) {
            if (SystemClock.elapsedRealtime() > deadline) return false
            // Any packet into the tunnel makes wireguard-go initiate the handshake now.
            if (host != null && name.isNotBlank()) probe(host, name, 700) else delay(300)
        }
        if (host == null || name.isBlank()) return true
        repeat(3) {
            if (probe(host, name, 2_000).ok) return true
        }
        return false
    }

    private suspend fun bringDown() {
        expectingUp = false
        active = null
        inTransition = true
        try {
            withContext(Dispatchers.IO) { backend.setState(tunnel, Tunnel.State.DOWN, null) }
        } catch (e: Exception) {
            if (e is CancellationException) throw e
            Log.w(TAG, "tunnel down failed: ${e.javaClass.simpleName}")
        } finally {
            inTransition = false
        }
    }

    private suspend fun stop(userInitiated: Boolean) {
        control.withLock {
            val before = state.value
            if (userInitiated) settings.update { it.copy(wantConnected = false) }
            if (before.phase == Phase.DISCONNECTED && sessionJob == null) return
            state.update { it.copy(phase = Phase.DISCONNECTING) }
            sessionJob?.cancelAndJoin()
            sessionJob = null
            bringDown()
            network.stop()
            state.value = VpnState()
            if (before.phase == Phase.CONNECTED) {
                report("disconnected", serverId = before.server?.id, rx = before.stats.rxBytes, tx = before.stats.txBytes)
            }
        }
    }

    private suspend fun onRevoked() {
        control.withLock {
            sessionJob?.cancelAndJoin()
            sessionJob = null
            expectingUp = false
            active = null
            network.stop()
            settings.update { it.copy(wantConnected = false) }
            state.value = VpnState(phase = Phase.ERROR, error = VpnError("vpn_revoked"))
        }
    }

    private fun onConnected(cfg: TunnelConfig) {
        settings.addRecent(cfg.serverId)
        val opts = routingOptions()
        val (included, excluded) = TunnelPlanner.applications(opts)
        val details = TunnelDetails(
            addresses = cfg.iface.addresses,
            dns = cfg.iface.dns,
            mtu = if (cfg.iface.mtu == 0) TunnelPlanner.MIN_MTU else cfg.iface.mtu.coerceIn(TunnelPlanner.MIN_MTU, TunnelPlanner.MAX_MTU),
            routes = TunnelPlanner.routes(cfg, opts).size,
            endpoint = cfg.peer.endpoint,
            splitMode = opts.splitMode,
            splitApps = included.size + excluded.size,
        )
        state.update {
            it.copy(
                phase = Phase.CONNECTED,
                server = cfg.toActiveServer(),
                error = null,
                attempt = 0,
                candidates = 0,
                retryInSeconds = 0,
                details = details,
                stats = TrafficStats(connectedAt = System.currentTimeMillis()),
                latencyMs = servers.latency.value[cfg.serverId]?.rttMs,
            )
        }
        report("connected", serverId = cfg.serverId, protocol = cfg.protocol)
    }

    // ---- Planning -------------------------------------------------------

    private suspend fun obtainPlan(serverId: String?, preferCache: Boolean): List<TunnelConfig> {
        val cached = loadPlan()
        val cacheUsable = cached.isNotEmpty() && (serverId == null || cached.first().serverId == serverId)
        if (preferCache && cacheUsable) return cached
        return try {
            fetchPlan(serverId).also { savePlan(it) }
        } catch (e: ApiException) {
            // Offline, captive or the API is unreachable (e.g. lockdown): reuse the last plan.
            if (e.isNetwork && cacheUsable) cached else throw e
        }
    }

    private suspend fun fetchPlan(serverId: String?): List<TunnelConfig> {
        if (session.sessionState.value is SessionState.Loading) session.restore()
        if (!session.signedIn) throw ApiException(401, "session_expired", "Sign in to connect.")
        var binding = session.ensureDevice()
        val rotationHours = settings.current.keyRotationHours
        if (rotationHours > 0 && session.keyAgeHours() >= rotationHours) {
            try {
                session.rotateKey()
                binding = session.ensureDevice()
            } catch (e: ApiException) {
                if (e.isNetwork) throw e
                Log.w(TAG, "scheduled key rotation failed: ${e.code}")
            }
        }
        val list = servers.refresh()
        if (!servers.latencyIsFresh()) servers.measure(list)
        val ranking = try {
            servers.rank(PROTOCOL)
        } catch (e: ApiException) {
            if (e.isNetwork) throw e
            emptyList()
        }
        val eligible = ranking.filter { it.excluded == null }.map { it.serverId }
        val fallback = list.filter { it.online && PROTOCOL in it.protocols }.sortedBy { it.loadPercent }.map { it.id }
        val ordered = (listOfNotNull(serverId) + eligible.ifEmpty { fallback }).distinct().take(MAX_CANDIDATES)
        if (ordered.isEmpty()) throw ApiException(-1, "no_server_available", "No server is available for your plan right now.")
        val deviceId = binding.deviceId
        val results = coroutineScope {
            ordered.map { id ->
                async {
                    try {
                        Result.success(api.issueConfig(ConfigRequest(deviceId, id, PROTOCOL)))
                    } catch (e: ApiException) {
                        Result.failure(e)
                    }
                }
            }.awaitAll()
        }
        // An explicitly chosen server that cannot be used is reported, not silently replaced.
        if (serverId != null) results.first().exceptionOrNull()?.let { throw it }
        val configs = results.mapNotNull { it.getOrNull()?.config }.filter { it.transport.type == "udp" }
        if (configs.isEmpty()) {
            throw results.firstNotNullOfOrNull { it.exceptionOrNull() }
                ?: ApiException(-1, "no_server_available", "No server is available right now.")
        }
        return configs
    }

    private fun loadPlan(): List<TunnelConfig> = store.get(SecureStore.KEY_PLAN)?.let {
        runCatching { json.decodeFromString(planSerializer, it) }.getOrNull()
    } ?: emptyList()

    private fun savePlan(configs: List<TunnelConfig>) {
        store.put(SecureStore.KEY_PLAN, json.encodeToString(planSerializer, configs))
    }

    // ---- Helpers --------------------------------------------------------

    private fun routingOptions(): RoutingOptions {
        val s = settings.current
        return RoutingOptions(s.allowLan, s.blockIpv6Leaks, s.splitMode, s.splitApps, appContext.packageName)
    }

    private fun latestHandshake(peer: Key): Long = try {
        backend.getStatistics(tunnel).peer(peer)?.latestHandshakeEpochMillis() ?: 0L
    } catch (e: Exception) {
        0L
    }

    private fun sessionValid(peer: Key): Boolean {
        val handshake = latestHandshake(peer)
        return handshake > 0 && System.currentTimeMillis() - handshake < SESSION_VALID_MS
    }

    private fun probeHost(cfg: TunnelConfig): InetAddress? =
        TunnelPlanner.probeAddress(cfg)?.let { IpPrefix.parseAddress(it) }?.let { InetAddress.getByAddress(it) }

    private suspend fun probe(host: InetAddress, name: String, timeoutMs: Int): DnsResult =
        withContext(Dispatchers.IO) { DnsProbe.query(host, name, timeoutMs) }

    private fun report(
        event: String,
        serverId: String? = null,
        protocol: String? = null,
        errorCode: String? = null,
        rx: Long? = null,
        tx: Long? = null,
    ) {
        val deviceId = session.storedDeviceId() ?: return
        scope.launch {
            try {
                api.reportStatus(deviceId, DeviceStatusReport(event, serverId, protocol, rx, tx, errorCode, appVersion))
            } catch (e: ApiException) {
                // Best effort: status reports never affect the connection.
            }
        }
    }

    private fun TunnelConfig.toActiveServer() =
        ActiveServer(serverId, serverName, countryCode, city, peer.endpoint, protocol)

    private fun ApiException.toVpnError(): VpnError = when (code) {
        "invalid_token", "unauthorized" -> VpnError("session_expired", message.orEmpty())
        else -> VpnError(code, message.orEmpty())
    }

    private fun BackendException.toVpnError(): VpnError = when (reason) {
        BackendException.Reason.VPN_NOT_AUTHORIZED -> VpnError("vpn_permission_required")
        BackendException.Reason.DNS_RESOLUTION_FAILURE -> VpnError("network_error", "server address could not be resolved")
        else -> VpnError("tunnel_start_failed", reason.name)
    }

    companion object {
        const val PROTOCOL = "wireguard"
        private const val TAG = "TunnelController"
        private const val TUNNEL_NAME = "patrik"
        private const val MAX_CANDIDATES = 3
        private const val MAX_RETRIES = 5
        private val BACKOFF_SECONDS = intArrayOf(3, 10, 30, 60, 120)
        private const val HANDSHAKE_TIMEOUT_MS = 10_000L
        /** WireGuard rejects sessions older than 180 s; allow a margin for rekeying. */
        private const val STALE_HANDSHAKE_MS = 190_000L
        /** A handshake younger than REKEY_AFTER_TIME (120 s) proves a usable session. */
        private const val SESSION_VALID_MS = 120_000L
        private const val IDLE_BEFORE_PROBE_MS = 30_000L
        private const val PROBE_INTERVAL_MS = 60_000L
    }
}
