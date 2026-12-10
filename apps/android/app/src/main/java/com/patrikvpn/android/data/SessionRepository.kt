package com.patrikvpn.android.data

import com.wireguard.crypto.Key
import com.wireguard.crypto.KeyPair
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.Json

sealed interface SessionState {
    data object Loading : SessionState
    data object SignedOut : SessionState
    data class SignedIn(val user: UserSummary, val offline: Boolean = false) : SessionState
}

/** The registered device this session is bound to and its WireGuard private key. */
class DeviceBinding(val deviceId: String, val privateKey: String)

/**
 * Authentication and device registration.
 *
 * The WireGuard private key is generated on the device and never leaves it;
 * only the public key is registered. Native sessions are bound to their device
 * by the server (at registration or when signing in with the stored device id),
 * which configuration issuance requires.
 */
class SessionRepository(
    private val api: ApiClient,
    private val store: SecureStore,
    private val settings: SettingsStore,
    private val json: Json,
    private val deviceName: String,
    private val appVersion: String,
) {
    private val state = MutableStateFlow<SessionState>(SessionState.Loading)
    private val deviceMutex = Mutex()
    private val restoreMutex = Mutex()

    val sessionState: StateFlow<SessionState> = state.asStateFlow()

    init {
        api.onAuthenticated = { user ->
            store.put(SecureStore.KEY_USER, json.encodeToString(UserSummary.serializer(), user))
            state.value = SessionState.SignedIn(user)
        }
    }

    val signedIn: Boolean get() = state.value is SessionState.SignedIn

    /**
     * Restores the stored session once at start-up (UI, boot or Always-on start,
     * whichever comes first). Offline starts keep the cached identity; the next
     * API call refreshes the tokens transparently.
     */
    suspend fun restore() = restoreMutex.withLock {
        if (state.value !is SessionState.Loading) return@withLock
        if (!api.hasSession()) {
            state.value = SessionState.SignedOut
            return@withLock
        }
        try {
            if (!api.refreshSession()) signOutLocally()
        } catch (e: ApiException) {
            val cached = cachedUser()
            state.value = if (cached != null) SessionState.SignedIn(cached, offline = true) else SessionState.SignedOut
        }
    }

    suspend fun login(email: String, password: String, totp: String?, recovery: String?) {
        api.login(
            LoginRequest(
                email = email.trim(),
                password = password,
                totpCode = totp?.trim()?.takeIf { it.isNotEmpty() },
                recoveryCode = recovery?.trim()?.takeIf { it.isNotEmpty() },
                deviceId = store.get(SecureStore.KEY_DEVICE_ID),
            ),
        )
    }

    suspend fun register(email: String, password: String, locale: String) {
        api.register(RegisterRequest(email = email.trim(), password = password, locale = locale))
    }

    suspend fun forgotPassword(email: String) = api.forgotPassword(email.trim())

    suspend fun resendVerification() = api.resendVerification()

    /** Signs out on the server (best effort) and forgets the session locally. */
    suspend fun logout() {
        try {
            api.logout()
        } catch (e: ApiException) {
            api.clearSession()
        }
        signOutLocally()
    }

    /** Called when the server rejected the session (revoked, expired, suspended). */
    fun signOutLocally() {
        api.clearSession()
        store.clear(SecureStore.KEY_USER, SecureStore.KEY_PLAN)
        state.value = SessionState.SignedOut
    }

    fun storedPrivateKey(): String? = store.get(SecureStore.KEY_WG_PRIVATE)

    fun storedDeviceId(): String? = store.get(SecureStore.KEY_DEVICE_ID)

    fun keyAgeHours(now: Long = System.currentTimeMillis()): Long {
        val created = settings.current.keyCreatedAt
        return if (created <= 0) 0 else (now - created) / 3_600_000L
    }

    /**
     * Returns the device registration bound to the current session, registering
     * this device (or repairing a stale registration) when needed.
     */
    suspend fun ensureDevice(): DeviceBinding = deviceMutex.withLock {
        promotePendingKey()
        var privateKey = store.get(SecureStore.KEY_WG_PRIVATE) ?: newKey()
        val publicKey = publicKeyOf(privateKey)
        val mine = api.devices().firstOrNull { it.wgPublicKey == publicKey }
        if (mine != null && mine.current) {
            store.put(SecureStore.KEY_DEVICE_ID, mine.id)
            return@withLock DeviceBinding(mine.id, privateKey)
        }
        if (mine != null) {
            // Registered earlier but this session is not bound to it (local data was
            // partially lost). Replace it so the new registration binds this session.
            try {
                api.revokeDevice(mine.id)
            } catch (e: ApiException) {
                if (e.isNetwork) throw e
            }
            privateKey = newKey()
        }
        val device = try {
            api.createDevice(CreateDeviceRequest(deviceName, "android", publicKeyOf(privateKey), appVersion))
        } catch (e: ApiException) {
            if (e.code != "key_in_use") throw e
            // The key belongs to another account's device (shared phone): start fresh.
            privateKey = newKey()
            api.createDevice(CreateDeviceRequest(deviceName, "android", publicKeyOf(privateKey), appVersion))
        }
        store.put(SecureStore.KEY_DEVICE_ID, device.id)
        store.put(SecureStore.KEY_PLAN, null)
        // Re-issue tokens so the session reflects its new device binding.
        api.refreshSession()
        DeviceBinding(device.id, privateKey)
    }

    /**
     * Rotates the device's WireGuard key: the new key is persisted as "pending"
     * before the server is told, so a crash in between can be recovered.
     */
    suspend fun rotateKey() = deviceMutex.withLock {
        val deviceId = store.get(SecureStore.KEY_DEVICE_ID)
            ?: throw ApiException(-1, "device_not_found", "This device is not registered yet.")
        val pair = KeyPair()
        store.put(KEY_PENDING, pair.privateKey.toBase64())
        api.rotateDeviceKey(deviceId, pair.publicKey.toBase64())
        store.put(SecureStore.KEY_WG_PRIVATE, pair.privateKey.toBase64())
        store.put(KEY_PENDING, null)
        store.put(SecureStore.KEY_PLAN, null)
        settings.update { it.copy(keyCreatedAt = System.currentTimeMillis()) }
    }

    suspend fun devices(): List<Device> = api.devices()

    suspend fun revokeDevice(id: String) = api.revokeDevice(id)

    suspend fun profile(): Profile = api.profile()

    suspend fun subscription(): SubscriptionInfo = api.subscription()

    private suspend fun promotePendingKey() {
        val pending = store.get(KEY_PENDING) ?: return
        val pendingPublic = publicKeyOf(pending)
        if (api.devices().any { it.wgPublicKey == pendingPublic }) {
            store.put(SecureStore.KEY_WG_PRIVATE, pending)
            settings.update { it.copy(keyCreatedAt = System.currentTimeMillis()) }
        }
        store.put(KEY_PENDING, null)
    }

    private fun newKey(): String {
        val key = KeyPair().privateKey.toBase64()
        store.put(SecureStore.KEY_WG_PRIVATE, key)
        settings.update { it.copy(keyCreatedAt = System.currentTimeMillis()) }
        return key
    }

    private fun cachedUser(): UserSummary? = store.get(SecureStore.KEY_USER)?.let {
        runCatching { json.decodeFromString(UserSummary.serializer(), it) }.getOrNull()
    }

    companion object {
        private const val KEY_PENDING = "wg_private_key_pending"

        fun publicKeyOf(privateKeyBase64: String): String =
            KeyPair(Key.fromBase64(privateKeyBase64)).publicKey.toBase64()
    }
}
