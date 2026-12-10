package com.patrikvpn.android.ui

import android.app.Application
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.VpnService
import android.os.SystemClock
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.patrikvpn.android.LocaleSupport
import com.patrikvpn.android.PatrikApp
import com.patrikvpn.android.data.ApiException
import com.patrikvpn.android.data.AppSettings
import com.patrikvpn.android.data.Device
import com.patrikvpn.android.data.Profile
import com.patrikvpn.android.data.PrivacyMode
import com.patrikvpn.android.data.ProtocolInfo
import com.patrikvpn.android.data.RoutingPolicy
import com.patrikvpn.android.data.SessionState
import com.patrikvpn.android.data.SubscriptionInfo
import com.patrikvpn.android.vpn.DnsResult
import com.patrikvpn.android.vpn.TunnelService
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChangedBy
import kotlinx.coroutines.launch

/** A transient message for the snackbar: an info key or an error code. */
data class UiEvent(val code: String, val message: String? = null)

data class AccountData(
    val profile: Profile? = null,
    val devices: List<Device> = emptyList(),
    val subscription: SubscriptionInfo? = null,
    val loading: Boolean = false,
    val error: UiEvent? = null,
)

data class Diagnostics(
    val apiReachable: Boolean,
    val apiLatencyMs: Long?,
    val apiError: UiEvent?,
    val serversOnline: Int?,
    val serversTotal: Int?,
    val dnsProbe: DnsResult?,
    val alwaysOn: Boolean?,
    val lockdown: Boolean?,
    val privateDns: String,
    val network: String,
    val backendVersion: String,
    val vpnPermission: Boolean,
)

class MainViewModel(app: Application) : AndroidViewModel(app) {
    private val c = (app as PatrikApp).container

    val session: StateFlow<SessionState> = c.session.sessionState
    val vpn = c.tunnel.vpnState
    val settings: StateFlow<AppSettings> = c.settings.settings
    val servers = c.servers.servers
    val latency = c.servers.latency
    val appVersion: String = c.appVersion

    private val accountState = MutableStateFlow(AccountData())
    private val policyState = MutableStateFlow<RoutingPolicy?>(null)
    private val protocolState = MutableStateFlow<List<ProtocolInfo>>(emptyList())
    private val eventFlow = MutableSharedFlow<UiEvent>(extraBufferCapacity = 8)
    private val measuringState = MutableStateFlow(false)
    private val diagnosticsState = MutableStateFlow<Diagnostics?>(null)
    private val diagnosticsBusy = MutableStateFlow(false)
    private val authBusyState = MutableStateFlow(false)
    private val authErrorState = MutableStateFlow<UiEvent?>(null)
    private val mfaState = MutableStateFlow(false)

    val account: StateFlow<AccountData> = accountState.asStateFlow()
    val policy: StateFlow<RoutingPolicy?> = policyState.asStateFlow()
    val protocols: StateFlow<List<ProtocolInfo>> = protocolState.asStateFlow()
    val events: SharedFlow<UiEvent> = eventFlow.asSharedFlow()
    val measuring: StateFlow<Boolean> = measuringState.asStateFlow()
    val diagnostics: StateFlow<Diagnostics?> = diagnosticsState.asStateFlow()
    val diagnosticsRunning: StateFlow<Boolean> = diagnosticsBusy.asStateFlow()
    val authBusy: StateFlow<Boolean> = authBusyState.asStateFlow()
    val authError: StateFlow<UiEvent?> = authErrorState.asStateFlow()
    val mfaRequired: StateFlow<Boolean> = mfaState.asStateFlow()

    init {
        viewModelScope.launch { c.session.restore() }
        viewModelScope.launch {
            c.api.sessionExpired.collect {
                c.tunnel.disconnect()
                c.session.signOutLocally()
                eventFlow.emit(UiEvent("session_expired"))
            }
        }
        viewModelScope.launch {
            session.distinctUntilChangedBy { it is SessionState.SignedIn }.collect {
                if (it is SessionState.SignedIn) refreshServers(measure = !vpn.value.active)
            }
        }
        loadPolicy()
    }

    // ---- Authentication -------------------------------------------------

    fun login(email: String, password: String, code: String?, recovery: Boolean) = authAction {
        c.session.login(email, password, totp = if (recovery) null else code, recovery = if (recovery) code else null)
        mfaState.value = false
    }

    fun register(email: String, password: String, locale: String) = authAction {
        c.session.register(email, password, locale)
    }

    fun forgotPassword(email: String) = viewModelScope.launch {
        try {
            c.session.forgotPassword(email)
            eventFlow.emit(UiEvent("reset_sent"))
        } catch (e: ApiException) {
            eventFlow.emit(UiEvent(e.code, e.message))
        }
    }

    fun clearAuthError() {
        authErrorState.value = null
        mfaState.value = false
    }

    fun logout() = viewModelScope.launch {
        c.tunnel.disconnect()
        c.session.logout()
        accountState.value = AccountData()
    }

    private fun authAction(block: suspend () -> Unit) = viewModelScope.launch {
        authBusyState.value = true
        authErrorState.value = null
        try {
            block()
        } catch (e: ApiException) {
            if (e.code == "mfa_required") mfaState.value = true else authErrorState.value = UiEvent(e.code, e.message)
        } finally {
            authBusyState.value = false
        }
    }

    // ---- VPN ------------------------------------------------------------

    /** Caller must have obtained the VPN consent (VpnService.prepare) first. */
    fun connect(serverId: String?) {
        if (!TunnelService.connect(getApplication(), serverId)) c.tunnel.connect(serverId)
    }

    fun disconnect() = c.tunnel.disconnect()

    fun selectServer(serverId: String?) {
        c.settings.update { it.copy(selectedServerId = serverId) }
        if (vpn.value.active) connect(serverId)
    }

    fun reconnect() {
        if (vpn.value.active) connect(settings.value.selectedServerId)
    }

    fun toggleFavorite(serverId: String) = c.settings.toggleFavorite(serverId)

    fun refreshServers(measure: Boolean) = viewModelScope.launch {
        try {
            val list = c.servers.refresh(force = true)
            // Measuring through an active tunnel would skew the results.
            if (measure && !vpn.value.active) {
                measuringState.value = true
                c.servers.measure(list)
            }
        } catch (e: ApiException) {
            eventFlow.emit(UiEvent(e.code, e.message))
        } finally {
            measuringState.value = false
        }
    }

    // ---- Settings -------------------------------------------------------

    fun updateSettings(transform: (AppSettings) -> AppSettings) = c.settings.update(transform)

    fun applyPrivacyMode(mode: PrivacyMode) = c.settings.applyPrivacyMode(mode)

    fun setLanguage(tag: String) {
        c.settings.update { it.copy(language = tag) }
        LocaleSupport.apply(getApplication(), tag)
    }

    fun loadPolicy() = viewModelScope.launch {
        try {
            policyState.value = c.api.routingPolicy()
            protocolState.value = c.api.protocols()
        } catch (e: ApiException) {
            // Shown as "unavailable" in settings; individual toggles still work.
        }
    }

    // ---- Account --------------------------------------------------------

    fun loadAccount() = viewModelScope.launch {
        accountState.value = accountState.value.copy(loading = true, error = null)
        try {
            val profile = async { c.session.profile() }
            val devices = async { c.session.devices() }
            val subscription = async { c.session.subscription() }
            accountState.value = AccountData(profile.await(), devices.await(), subscription.await())
        } catch (e: ApiException) {
            accountState.value = accountState.value.copy(loading = false, error = UiEvent(e.code, e.message))
        }
    }

    fun revokeDevice(id: String) = viewModelScope.launch {
        try {
            c.session.revokeDevice(id)
            eventFlow.emit(UiEvent("device_revoked"))
            loadAccount()
        } catch (e: ApiException) {
            eventFlow.emit(UiEvent(e.code, e.message))
        }
    }

    fun rotateKey() = viewModelScope.launch {
        try {
            c.session.rotateKey()
            eventFlow.emit(UiEvent("key_rotated"))
            // The old key no longer authenticates: reconnect with fresh configurations.
            reconnect()
            loadAccount()
        } catch (e: ApiException) {
            eventFlow.emit(UiEvent(e.code, e.message))
        }
    }

    fun resendVerification() = viewModelScope.launch {
        try {
            c.session.resendVerification()
            eventFlow.emit(UiEvent("verification_sent"))
        } catch (e: ApiException) {
            eventFlow.emit(UiEvent(e.code, e.message))
        }
    }

    // ---- Diagnostics ----------------------------------------------------

    /** Always-on VPN and "Block connections without VPN" status (null when unknown). */
    suspend fun systemKillSwitch(): Pair<Boolean?, Boolean?> = c.tunnel.systemKillSwitch()

    fun runDiagnostics() = viewModelScope.launch {
        if (diagnosticsBusy.value) return@launch
        diagnosticsBusy.value = true
        try {
            val started = SystemClock.elapsedRealtime()
            val status = try {
                Result.success(c.api.serviceStatus())
            } catch (e: ApiException) {
                Result.failure(e)
            }
            val apiLatency = SystemClock.elapsedRealtime() - started
            val (alwaysOn, lockdown) = if (vpn.value.active) c.tunnel.systemKillSwitch() else (null to null)
            val apiError = (status.exceptionOrNull() as? ApiException)?.let { UiEvent(it.code, it.message) }
            diagnosticsState.value = Diagnostics(
                apiReachable = status.isSuccess,
                apiLatencyMs = if (status.isSuccess) apiLatency else null,
                apiError = apiError,
                serversOnline = status.getOrNull()?.serversOnline,
                serversTotal = status.getOrNull()?.serversTotal,
                dnsProbe = c.tunnel.probeNow(),
                alwaysOn = alwaysOn,
                lockdown = lockdown,
                privateDns = privateDnsStatus(),
                network = c.tunnel.underlyingNetwork(),
                backendVersion = c.tunnel.backendVersion(),
                vpnPermission = VpnService.prepare(getApplication()) == null,
            )
        } finally {
            diagnosticsBusy.value = false
        }
    }

    @Suppress("DEPRECATION") // allNetworks: no synchronous replacement for a one-off report
    private fun privateDnsStatus(): String {
        val cm = getApplication<Application>().getSystemService(ConnectivityManager::class.java)
        val physical = cm.allNetworks.firstOrNull { network ->
            val caps = cm.getNetworkCapabilities(network)
            caps != null && !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN) &&
                caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
        } ?: return "unknown"
        val link = cm.getLinkProperties(physical) ?: return "unknown"
        return when {
            !link.isPrivateDnsActive -> "off"
            link.privateDnsServerName != null -> "strict (${link.privateDnsServerName})"
            else -> "automatic"
        }
    }
}
