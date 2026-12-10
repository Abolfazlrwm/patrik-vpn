package com.patrikvpn.android.data

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

// DTOs mirroring the PATRIK VPN REST API (backend/internal/api/openapi.yaml,
// packages/api-client/src/types.ts). Unknown fields are ignored so older app
// versions keep working when the API grows.

@Serializable
data class ApiErrorBody(
    val code: String = "http_error",
    val message: String = "",
    val fields: Map<String, String>? = null,
)

@Serializable
data class ApiErrorEnvelope(val error: ApiErrorBody? = null)

@Serializable
data class UserSummary(
    val id: String,
    val email: String,
    @SerialName("email_verified") val emailVerified: Boolean = false,
    @SerialName("mfa_enabled") val mfaEnabled: Boolean = false,
    val roles: List<String> = emptyList(),
    val locale: String = "en",
)

@Serializable
data class AuthResult(
    @SerialName("access_token") val accessToken: String,
    @SerialName("token_type") val tokenType: String = "Bearer",
    @SerialName("expires_in") val expiresIn: Long = 0,
    @SerialName("refresh_token") val refreshToken: String? = null,
    @SerialName("session_id") val sessionId: String = "",
    val user: UserSummary,
)

@Serializable
data class LoginRequest(
    val email: String,
    val password: String,
    @SerialName("totp_code") val totpCode: String? = null,
    @SerialName("recovery_code") val recoveryCode: String? = null,
    val client: String = "android",
    @SerialName("device_id") val deviceId: String? = null,
)

@Serializable
data class RegisterRequest(
    val email: String,
    val password: String,
    val locale: String,
    val client: String = "android",
)

@Serializable
data class RefreshRequest(@SerialName("refresh_token") val refreshToken: String)

@Serializable
data class EmailRequest(val email: String)

@Serializable
data class Entitlements(
    @SerialName("plan_id") val planId: String = "",
    @SerialName("plan_name") val planName: String = "",
    val tier: String = "free",
    @SerialName("device_limit") val deviceLimit: Int = 1,
    @SerialName("data_limit_bytes") val dataLimitBytes: Long? = null,
    @SerialName("used_bytes") val usedBytes: Long = 0,
    val multihop: Boolean = false,
    val obfuscation: Boolean = false,
    @SerialName("active_devices") val activeDevices: Int = 0,
    @SerialName("period_end") val periodEnd: String? = null,
    val status: String = "",
    @SerialName("cancel_at_period_end") val cancelAtPeriodEnd: Boolean = false,
)

@Serializable
data class Profile(
    val id: String,
    val email: String,
    @SerialName("email_verified") val emailVerified: Boolean = false,
    @SerialName("mfa_enabled") val mfaEnabled: Boolean = false,
    @SerialName("display_name") val displayName: String = "",
    val locale: String = "en",
    val entitlements: Entitlements = Entitlements(),
    @SerialName("current_device_id") val currentDeviceId: String? = null,
)

@Serializable
data class Device(
    val id: String,
    val name: String,
    val platform: String,
    @SerialName("wg_public_key") val wgPublicKey: String,
    @SerialName("client_version") val clientVersion: String = "",
    @SerialName("created_at") val createdAt: String = "",
    @SerialName("last_seen_at") val lastSeenAt: String? = null,
    @SerialName("key_rotated_at") val keyRotatedAt: String? = null,
    @SerialName("active_configs") val activeConfigs: Int = 0,
    val current: Boolean = false,
)

@Serializable
data class DeviceList(val devices: List<Device> = emptyList())

@Serializable
data class CreateDeviceRequest(
    val name: String,
    val platform: String = "android",
    @SerialName("wg_public_key") val wgPublicKey: String,
    @SerialName("client_version") val clientVersion: String,
)

@Serializable
data class RotateKeyRequest(@SerialName("wg_public_key") val wgPublicKey: String)

@Serializable
data class DeviceStatusReport(
    val event: String,
    @SerialName("server_id") val serverId: String? = null,
    val protocol: String? = null,
    @SerialName("rx_bytes") val rxBytes: Long? = null,
    @SerialName("tx_bytes") val txBytes: Long? = null,
    @SerialName("error_code") val errorCode: String? = null,
    @SerialName("client_version") val clientVersion: String? = null,
)

@Serializable
data class PingTarget(val host: String, val port: Int)

@Serializable
data class Server(
    val id: String,
    val name: String,
    @SerialName("country_code") val countryCode: String,
    val city: String = "",
    val region: String = "",
    val tier: String = "free",
    val status: String = "offline",
    @SerialName("load_percent") val loadPercent: Double = 0.0,
    val protocols: List<String> = emptyList(),
    @SerialName("multihop_entry") val multihopEntry: Boolean = false,
    @SerialName("multihop_exit") val multihopExit: Boolean = false,
    val ping: PingTarget? = null,
) {
    val online: Boolean get() = status == "online"
    val premium: Boolean get() = tier == "premium"
}

@Serializable
data class ServerList(val servers: List<Server> = emptyList())

@Serializable
data class ProtocolInfo(
    val id: String,
    val name: String,
    val description: String = "",
    @SerialName("requires_obfuscation_plan") val requiresObfuscationPlan: Boolean = false,
    val enabled: Boolean = true,
)

@Serializable
data class ProtocolList(val protocols: List<ProtocolInfo> = emptyList())

@Serializable
data class TunnelInterface(
    val addresses: List<String>,
    val dns: List<String> = emptyList(),
    val mtu: Int = 0,
)

@Serializable
data class TunnelPeer(
    @SerialName("public_key") val publicKey: String,
    val endpoint: String,
    @SerialName("allowed_ips") val allowedIps: List<String>,
    @SerialName("persistent_keepalive") val persistentKeepalive: Int = 25,
)

@Serializable
data class TunnelTransport(val type: String = "udp")

@Serializable
data class TunnelHealth(
    @SerialName("probe_ip") val probeIp: String = "",
    @SerialName("dns_probe_name") val dnsProbeName: String = "",
)

@Serializable
data class TunnelConfig(
    @SerialName("config_id") val configId: String,
    @SerialName("server_id") val serverId: String,
    @SerialName("server_name") val serverName: String = "",
    @SerialName("country_code") val countryCode: String = "",
    val city: String = "",
    @SerialName("node_id") val nodeId: String = "",
    val protocol: String = "wireguard",
    @SerialName("interface") val iface: TunnelInterface,
    val peer: TunnelPeer,
    val transport: TunnelTransport = TunnelTransport(),
    val health: TunnelHealth = TunnelHealth(),
    @SerialName("issued_at") val issuedAt: String = "",
)

@Serializable
data class ConfigRequest(
    @SerialName("device_id") val deviceId: String,
    @SerialName("server_id") val serverId: String,
    val protocol: String,
)

@Serializable
data class ConfigResponse(
    val config: TunnelConfig,
    val entry: TunnelConfig? = null,
    @SerialName("peer_ready") val peerReady: Boolean = false,
)

@Serializable
data class LatencySample(
    @SerialName("server_id") val serverId: String,
    @SerialName("rtt_ms") val rttMs: Double? = null,
    val failed: Boolean = false,
)

@Serializable
data class RecommendRequest(
    val protocol: String,
    val latencies: List<LatencySample>,
    val limit: Int? = null,
)

@Serializable
data class ScoreBreakdown(
    @SerialName("server_id") val serverId: String,
    val score: Double = 0.0,
    val latency: Double = 0.0,
    val load: Double = 0.0,
    val stability: Double = 0.0,
    val geo: Double = 0.0,
    val excluded: String? = null,
)

@Serializable
data class RecommendResponse(val ranking: List<ScoreBreakdown> = emptyList())

@Serializable
data class PrivacySettings(
    @SerialName("kill_switch") val killSwitch: Boolean = false,
    @SerialName("allow_lan") val allowLan: Boolean = true,
    @SerialName("dns_mode") val dnsMode: String = "tunnel",
    @SerialName("block_ipv6_leaks") val blockIpv6Leaks: Boolean = true,
    @SerialName("auto_reconnect") val autoReconnect: Boolean = true,
    @SerialName("prefer_obfuscation") val preferObfuscation: Boolean = false,
    val multihop: Boolean = false,
    @SerialName("key_rotation_hours") val keyRotationHours: Int = 720,
)

@Serializable
data class PrivacyMode(
    val id: String,
    val name: String,
    val description: String = "",
    val settings: PrivacySettings = PrivacySettings(),
)

@Serializable
data class RoutingPolicy(
    @SerialName("default_allowed_ips") val defaultAllowedIps: List<String> = emptyList(),
    @SerialName("lan_ranges") val lanRanges: List<String> = emptyList(),
    @SerialName("privacy_modes") val privacyModes: List<PrivacyMode> = emptyList(),
    @SerialName("default_mtu") val defaultMtu: Int = 1380,
)

@Serializable
data class Subscription(
    val id: String,
    @SerialName("plan_id") val planId: String,
    val status: String,
    val provider: String = "",
    @SerialName("current_period_end") val currentPeriodEnd: String? = null,
    @SerialName("cancel_at_period_end") val cancelAtPeriodEnd: Boolean = false,
)

@Serializable
data class SubscriptionInfo(
    val subscription: Subscription? = null,
    val entitlements: Entitlements = Entitlements(),
)

@Serializable
data class ServiceStatus(
    val api: String = "",
    @SerialName("servers_online") val serversOnline: Int = 0,
    @SerialName("servers_total") val serversTotal: Int = 0,
    @SerialName("checked_at") val checkedAt: String = "",
)
