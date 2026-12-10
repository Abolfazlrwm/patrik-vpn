package com.patrikvpn.android.vpn

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import com.patrikvpn.android.R
import com.patrikvpn.android.ui.Format
import com.patrikvpn.android.ui.Messages
import com.patrikvpn.android.ui.MainActivity

/** Ongoing connection notification (foreground service) and failure alerts. */
class Notifications(private val context: Context) {

    fun ongoing(state: VpnState): Notification {
        val server = state.server?.let { Format.serverLabel(it.name, it.city, it.countryCode) }
        val title = when (state.phase) {
            Phase.CONNECTED -> context.getString(R.string.notif_connected, server ?: "")
            Phase.CONNECTING -> context.getString(R.string.state_connecting)
            Phase.RECONNECTING -> context.getString(R.string.state_reconnecting)
            Phase.DISCONNECTING -> context.getString(R.string.state_disconnecting)
            Phase.DISCONNECTED, Phase.ERROR -> context.getString(R.string.state_disconnected)
        }
        val locale = context.resources.configuration.locales[0]
        val text = when (state.phase) {
            Phase.CONNECTED -> context.getString(
                R.string.notif_rates,
                Format.rate(state.stats.rxRate, locale),
                Format.rate(state.stats.txRate, locale),
            )
            Phase.CONNECTING, Phase.RECONNECTING -> when {
                state.retryInSeconds > 0 -> context.getString(R.string.retry_in, Format.number(state.retryInSeconds.toLong(), locale))
                state.candidates > 1 && server != null -> context.getString(
                    R.string.trying_server,
                    server,
                    Format.number(state.attempt.toLong(), locale),
                    Format.number(state.candidates.toLong(), locale),
                )
                else -> server.orEmpty()
            }
            else -> ""
        }
        return NotificationCompat.Builder(context, CHANNEL_STATUS)
            .setSmallIcon(if (state.phase == Phase.CONNECTED) R.drawable.ic_shield else R.drawable.ic_shield_off)
            .setContentTitle(title)
            .setContentText(text)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setSilent(true)
            .setShowWhen(false)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setContentIntent(openApp())
            .addAction(0, context.getString(R.string.action_disconnect), disconnect())
            .build()
    }

    fun showFailure(error: VpnError?, enabled: Boolean) {
        if (!enabled) return
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(context, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            return
        }
        val message = Messages.error(context, error?.code ?: "connection_lost", error?.message)
        val notification = NotificationCompat.Builder(context, CHANNEL_ALERTS)
            .setSmallIcon(R.drawable.ic_shield_off)
            .setContentTitle(context.getString(R.string.notif_failed))
            .setContentText(message)
            .setStyle(NotificationCompat.BigTextStyle().bigText(message))
            .setAutoCancel(true)
            .setCategory(NotificationCompat.CATEGORY_ERROR)
            .setContentIntent(openApp())
            .build()
        try {
            NotificationManagerCompat.from(context).notify(ALERT_ID, notification)
        } catch (e: SecurityException) {
            // Permission revoked between the check and the call.
        }
    }

    fun clearFailure() {
        NotificationManagerCompat.from(context).cancel(ALERT_ID)
    }

    private fun openApp(): PendingIntent = PendingIntent.getActivity(
        context,
        0,
        Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    private fun disconnect(): PendingIntent = PendingIntent.getService(
        context,
        1,
        Intent(context, TunnelService::class.java).setAction(TunnelService.ACTION_DISCONNECT),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    companion object {
        const val CHANNEL_STATUS = "vpn_status"
        const val CHANNEL_ALERTS = "vpn_alerts"
        const val ONGOING_ID = 1001
        private const val ALERT_ID = 1002

        fun createChannels(context: Context) {
            val manager = context.getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(
                NotificationChannel(CHANNEL_STATUS, context.getString(R.string.channel_status), NotificationManager.IMPORTANCE_LOW).apply {
                    description = context.getString(R.string.channel_status_desc)
                    setShowBadge(false)
                },
            )
            manager.createNotificationChannel(
                NotificationChannel(CHANNEL_ALERTS, context.getString(R.string.channel_alerts), NotificationManager.IMPORTANCE_DEFAULT).apply {
                    description = context.getString(R.string.channel_alerts_desc)
                },
            )
        }
    }
}
