package com.patrikvpn.android.ui

import android.content.Context
import com.patrikvpn.android.R

/** Maps stable API / engine error codes to localized, actionable messages. */
object Messages {
    fun error(context: Context, code: String, fallback: String?): String {
        val res = when (code) {
            "network_error" -> R.string.err_network
            "invalid_credentials" -> R.string.err_invalid_credentials
            "invalid_mfa_code" -> R.string.err_invalid_mfa
            "account_locked" -> R.string.err_account_locked
            "account_suspended" -> R.string.err_account_suspended
            "email_taken" -> R.string.err_email_taken
            "weak_password" -> R.string.err_weak_password
            "rate_limited" -> R.string.err_rate_limited
            "email_not_verified" -> R.string.err_email_not_verified
            "device_limit_reached", "device_limit_exceeded" -> R.string.err_device_limit
            "data_limit_reached" -> R.string.err_data_limit
            "plan_required" -> R.string.err_plan_required
            "server_full", "server_unavailable", "server_maintenance", "server_not_found" -> R.string.err_server_unavailable
            "no_server_available" -> R.string.err_no_server
            "protocol_unavailable" -> R.string.err_protocol_unavailable
            "vpn_permission_required" -> R.string.err_vpn_permission
            "vpn_revoked" -> R.string.err_vpn_revoked
            "handshake_timeout" -> R.string.err_handshake
            "all_servers_failed" -> R.string.err_all_failed
            "connection_lost" -> R.string.err_connection_lost
            "tunnel_start_failed" -> R.string.err_tunnel_start
            "invalid_configuration" -> R.string.err_invalid_config
            "device_key_missing", "device_not_found", "device_not_bound" -> R.string.err_device
            "session_expired" -> R.string.err_session_expired
            else -> null
        }
        return when {
            res != null -> context.getString(res)
            !fallback.isNullOrBlank() -> fallback
            else -> context.getString(R.string.err_generic)
        }
    }
}
