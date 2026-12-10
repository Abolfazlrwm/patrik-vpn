package com.patrikvpn.android.data

import java.io.IOException
import java.time.Duration
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.Json
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response

/** An API failure with the stable machine-readable code returned by the server. */
class ApiException(
    val status: Int,
    val code: String,
    message: String,
    val fields: Map<String, String>? = null,
    val retryAfterSeconds: Int? = null,
) : Exception(message) {
    /** True when the service could not be reached at all (offline, DNS, TLS, timeout). */
    val isNetwork: Boolean get() = status == 0
}

/** Persists the refresh token (encrypted at rest by [SecureStore]). */
interface TokenStore {
    fun refreshToken(): String?
    fun saveRefreshToken(token: String?)
}

/**
 * Typed client for the PATRIK VPN API.
 *
 * The access token lives only in memory; the rotating refresh token is kept by
 * [TokenStore]. Concurrent 401s trigger a single refresh (mutex); a refresh
 * that the server rejects clears the session and emits [sessionExpired],
 * while a network failure during refresh keeps the session for a later retry.
 */
class ApiClient(
    baseUrl: String,
    private val tokens: TokenStore,
    private val json: Json,
    private val userAgent: String,
    private val http: OkHttpClient = defaultHttpClient(),
) {
    private val base = baseUrl.trimEnd('/')
    private val refreshMutex = Mutex()
    private val expired = MutableSharedFlow<Unit>(extraBufferCapacity = 1)

    @Volatile
    private var accessToken: String? = null

    /** Invoked with every successful authentication (login, register, refresh). */
    @Volatile
    var onAuthenticated: ((UserSummary) -> Unit)? = null

    /** Emits when the stored session was rejected and the user must sign in again. */
    val sessionExpired: SharedFlow<Unit> = expired

    fun hasSession(): Boolean = tokens.refreshToken() != null

    fun clearSession() {
        accessToken = null
        tokens.saveRefreshToken(null)
    }

    // ---- Authentication -------------------------------------------------

    suspend fun login(request: LoginRequest): AuthResult =
        authenticate("/v1/auth/login", encode(LoginRequest.serializer(), request))

    suspend fun register(request: RegisterRequest): AuthResult =
        authenticate("/v1/auth/register", encode(RegisterRequest.serializer(), request))

    /** Exchanges the stored refresh token for new tokens. Returns false if there is no valid session. */
    suspend fun refreshSession(): Boolean = refresh(stale = accessToken)

    suspend fun logout() {
        try {
            sendUnit("POST", "/v1/auth/logout", null)
        } finally {
            clearSession()
        }
    }

    suspend fun resendVerification() = sendUnit("POST", "/v1/auth/resend-verification", null)

    suspend fun forgotPassword(email: String) =
        sendUnit("POST", "/v1/auth/password/forgot", encode(EmailRequest.serializer(), EmailRequest(email)), auth = false)

    // ---- Account --------------------------------------------------------

    suspend fun profile(): Profile = send("GET", "/v1/me", null, Profile.serializer())

    suspend fun subscription(): SubscriptionInfo = send("GET", "/v1/subscription", null, SubscriptionInfo.serializer())

    // ---- Devices --------------------------------------------------------

    suspend fun devices(): List<Device> = send("GET", "/v1/devices", null, DeviceList.serializer()).devices

    suspend fun createDevice(request: CreateDeviceRequest): Device =
        send("POST", "/v1/devices", encode(CreateDeviceRequest.serializer(), request), Device.serializer())

    suspend fun revokeDevice(id: String) = sendUnit("DELETE", "/v1/devices/${segment(id)}", null)

    suspend fun rotateDeviceKey(id: String, publicKey: String) =
        sendUnit("POST", "/v1/devices/${segment(id)}/rotate-key", encode(RotateKeyRequest.serializer(), RotateKeyRequest(publicKey)))

    suspend fun reportStatus(id: String, report: DeviceStatusReport) =
        sendUnit("POST", "/v1/devices/${segment(id)}/status", encode(DeviceStatusReport.serializer(), report))

    // ---- VPN ------------------------------------------------------------

    suspend fun servers(): List<Server> = send("GET", "/v1/vpn/servers", null, ServerList.serializer()).servers

    suspend fun protocols(): List<ProtocolInfo> =
        send("GET", "/v1/vpn/protocols", null, ProtocolList.serializer(), auth = false).protocols

    suspend fun routingPolicy(): RoutingPolicy =
        send("GET", "/v1/vpn/routing-policy", null, RoutingPolicy.serializer(), auth = false)

    suspend fun recommend(request: RecommendRequest): List<ScoreBreakdown> =
        send("POST", "/v1/vpn/recommend", encode(RecommendRequest.serializer(), request), RecommendResponse.serializer()).ranking

    suspend fun issueConfig(request: ConfigRequest): ConfigResponse =
        send("POST", "/v1/vpn/config", encode(ConfigRequest.serializer(), request), ConfigResponse.serializer())

    suspend fun serviceStatus(): ServiceStatus = send("GET", "/v1/status", null, ServiceStatus.serializer(), auth = false)

    // ---- Transport ------------------------------------------------------

    private suspend fun authenticate(path: String, payload: String): AuthResult {
        val result = send("POST", path, payload, AuthResult.serializer(), auth = false)
        apply(result)
        return result
    }

    private fun apply(result: AuthResult) {
        accessToken = result.accessToken
        result.refreshToken?.let { tokens.saveRefreshToken(it) }
        onAuthenticated?.invoke(result.user)
    }

    private fun <T> encode(serializer: KSerializer<T>, value: T): String = json.encodeToString(serializer, value)

    private suspend fun <T> send(
        method: String,
        path: String,
        payload: String?,
        out: KSerializer<T>,
        auth: Boolean = true,
    ): T {
        val text = exchange(method, path, payload, auth)
        return try {
            json.decodeFromString(out, text)
        } catch (e: SerializationException) {
            throw ApiException(-1, "bad_response", "The service returned an unexpected response.")
        } catch (e: IllegalArgumentException) {
            throw ApiException(-1, "bad_response", "The service returned an unexpected response.")
        }
    }

    private suspend fun sendUnit(method: String, path: String, payload: String?, auth: Boolean = true) {
        exchange(method, path, payload, auth)
    }

    private suspend fun exchange(method: String, path: String, payload: String?, auth: Boolean): String {
        var token: String? = null
        if (auth) {
            token = accessToken
            if (token == null && hasSession()) {
                refresh(stale = null)
                token = accessToken
            }
        }
        val first = raw(method, path, payload, token)
        if (auth && first.status == 401 && (first.code == "invalid_token" || first.code == "unauthorized")) {
            if (refresh(stale = token)) {
                return raw(method, path, payload, accessToken).bodyOrThrow()
            }
            expired.tryEmit(Unit)
        }
        return first.bodyOrThrow()
    }

    /**
     * Single-flight token refresh. Returns true when a usable access token is
     * available afterwards; throws [ApiException] for network/server errors so a
     * temporary outage never signs the user out.
     */
    private suspend fun refresh(stale: String?): Boolean = refreshMutex.withLock {
        val current = accessToken
        if (current != null && current != stale) return@withLock true
        val refreshToken = tokens.refreshToken() ?: return@withLock false
        val res = raw("POST", "/v1/auth/refresh", encode(RefreshRequest.serializer(), RefreshRequest(refreshToken)), null)
        when {
            res.status in 200..299 -> {
                val result = try {
                    json.decodeFromString(AuthResult.serializer(), res.body)
                } catch (e: SerializationException) {
                    throw ApiException(-1, "bad_response", "The service returned an unexpected response.")
                }
                apply(result)
                true
            }
            res.status == 0 || res.status >= 500 || res.status == 429 -> throw res.toException()
            else -> {
                // 400/401/403: the refresh token is invalid, reused or revoked.
                clearSession()
                false
            }
        }
    }

    private suspend fun raw(method: String, path: String, payload: String?, token: String?): RawResponse {
        val builder = Request.Builder()
            .url(base + path)
            .header("Accept", "application/json")
            .header("User-Agent", userAgent)
        if (token != null) builder.header("Authorization", "Bearer $token")
        val body: RequestBody? = when {
            payload != null -> payload.toRequestBody(JSON)
            method == "POST" || method == "PUT" || method == "PATCH" -> EMPTY
            else -> null
        }
        builder.method(method, body)
        // The body is read here, so the whole exchange must run off the main
        // thread: reading a body that has not fully arrived from Main threw
        // NetworkOnMainThreadException (crash found on the emulator).
        return withContext(Dispatchers.IO) { execute(builder) }
    }

    private suspend fun execute(builder: Request.Builder): RawResponse {
        return try {
            http.newCall(builder.build()).await().use { response ->
                val text = response.body.string()
                if (response.isSuccessful) {
                    RawResponse(response.code, text)
                } else {
                    val err = try {
                        json.decodeFromString(ApiErrorEnvelope.serializer(), text).error
                    } catch (e: Exception) {
                        null
                    }
                    RawResponse(
                        status = response.code,
                        body = text,
                        code = err?.code ?: "http_error",
                        message = err?.message?.takeIf { it.isNotBlank() } ?: "Request failed (${response.code}).",
                        fields = err?.fields,
                        retryAfter = response.header("Retry-After")?.trim()?.toIntOrNull(),
                    )
                }
            }
        } catch (e: IOException) {
            RawResponse(0, "", "network_error", "The service could not be reached. Check your connection.")
        }
    }

    private data class RawResponse(
        val status: Int,
        val body: String,
        val code: String? = null,
        val message: String? = null,
        val fields: Map<String, String>? = null,
        val retryAfter: Int? = null,
    ) {
        fun toException() = ApiException(status, code ?: "http_error", message ?: "Request failed.", fields, retryAfter)

        fun bodyOrThrow(): String = if (status in 200..299) body else throw toException()
    }

    companion object {
        private val JSON = "application/json; charset=utf-8".toMediaType()
        private val EMPTY = ByteArray(0).toRequestBody(null)

        /**
         * JSON settings for the API: unknown fields ignored (forward compatible),
         * defaults encoded (e.g. "client":"android" must always be sent), nulls omitted.
         */
        fun defaultJson(): Json = Json {
            ignoreUnknownKeys = true
            encodeDefaults = true
            explicitNulls = false
            coerceInputValues = true
        }

        fun defaultHttpClient(): OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(Duration.ofSeconds(10))
            .readTimeout(Duration.ofSeconds(20))
            .writeTimeout(Duration.ofSeconds(20))
            .callTimeout(Duration.ofSeconds(30))
            .retryOnConnectionFailure(true)
            .build()

        private fun segment(id: String): String = java.net.URLEncoder.encode(id, "UTF-8").replace("+", "%20")
    }
}

/** Suspends until the call completes; cancelling the coroutine cancels the HTTP call. */
suspend fun Call.await(): Response = suspendCancellableCoroutine { cont ->
    cont.invokeOnCancellation { cancel() }
    enqueue(object : Callback {
        override fun onFailure(call: Call, e: IOException) {
            if (cont.isActive) cont.resumeWithException(e)
        }

        override fun onResponse(call: Call, response: Response) {
            if (cont.isActive) cont.resume(response) else response.close()
        }
    })
}
