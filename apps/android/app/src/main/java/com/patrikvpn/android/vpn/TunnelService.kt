package com.patrikvpn.android.vpn

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.VpnService
import android.os.Build
import android.os.IBinder
import android.os.SystemClock
import android.util.Log
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import com.patrikvpn.android.LocaleSupport
import com.patrikvpn.android.PatrikApp
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch

/**
 * Foreground service that keeps a user-initiated connection supervised while
 * the UI is closed and shows its status. The tunnel itself is owned by the
 * process-wide [TunnelController]; this service only mirrors it.
 */
class TunnelService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private lateinit var notifications: Notifications
    private var observer: Job? = null
    private var sawActive = false
    private var lastPhase: Phase? = null
    private var lastUpdateAt = 0L

    private val container get() = (application as PatrikApp).container

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(LocaleSupport.wrap(newBase))
    }

    override fun onCreate() {
        super.onCreate()
        notifications = Notifications(this)
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val controller = container.tunnel
        // startForegroundService() requires startForeground() promptly, whatever the action.
        enterForeground(controller.vpnState.value)
        when (intent?.action) {
            ACTION_CONNECT -> {
                sawActive = false
                notifications.clearFailure()
                controller.connect(intent.getStringExtra(EXTRA_SERVER))
            }
            ACTION_RESTORE -> {
                sawActive = controller.vpnState.value.active
                controller.restore()
            }
            ACTION_DISCONNECT -> {
                if (!controller.vpnState.value.active && controller.vpnState.value.phase != Phase.DISCONNECTING) {
                    shutdown()
                    return START_NOT_STICKY
                }
                controller.disconnect()
            }
            null -> {
                // Restarted by the system after the process was killed (START_STICKY).
                if (container.settings.current.wantConnected && VpnService.prepare(this) == null) {
                    sawActive = false
                    controller.restore()
                } else {
                    shutdown()
                    return START_NOT_STICKY
                }
            }
        }
        observe()
        return START_STICKY
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }

    private fun observe() {
        if (observer != null) return
        observer = scope.launch {
            container.tunnel.vpnState.collect { render(it) }
        }
    }

    private fun render(state: VpnState) {
        if (state.active || state.phase == Phase.DISCONNECTING) sawActive = true
        val finished = sawActive && (state.phase == Phase.DISCONNECTED || state.phase == Phase.ERROR)
        if (finished) {
            if (state.phase == Phase.ERROR) notifications.showFailure(state.error, container.settings.current.notifications)
            shutdown()
            return
        }
        // Phase changes are shown at once; traffic figures at most every 2 s (battery).
        val now = SystemClock.elapsedRealtime()
        if (state.phase != lastPhase || now - lastUpdateAt >= 2_000) {
            lastPhase = state.phase
            lastUpdateAt = now
            enterForeground(state)
        }
    }

    private fun enterForeground(state: VpnState) {
        val type = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
        } else {
            0
        }
        ServiceCompat.startForeground(this, Notifications.ONGOING_ID, notifications.ongoing(state), type)
    }

    private fun shutdown() {
        observer?.cancel()
        observer = null
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    companion object {
        const val ACTION_CONNECT = "com.patrikvpn.android.action.CONNECT"
        const val ACTION_DISCONNECT = "com.patrikvpn.android.action.DISCONNECT"
        const val ACTION_RESTORE = "com.patrikvpn.android.action.RESTORE"
        private const val EXTRA_SERVER = "server_id"
        private const val TAG = "TunnelService"

        /** Starts a connection; returns false if the system refused the foreground start. */
        fun connect(context: Context, serverId: String?): Boolean =
            start(context, Intent(context, TunnelService::class.java).setAction(ACTION_CONNECT).putExtra(EXTRA_SERVER, serverId))

        fun restore(context: Context): Boolean =
            start(context, Intent(context, TunnelService::class.java).setAction(ACTION_RESTORE))

        private fun start(context: Context, intent: Intent): Boolean = try {
            ContextCompat.startForegroundService(context, intent)
            true
        } catch (e: IllegalStateException) {
            // ForegroundServiceStartNotAllowedException (Android 12+) or background start limits.
            Log.w(TAG, "foreground start refused: ${e.javaClass.simpleName}")
            false
        }
    }
}
