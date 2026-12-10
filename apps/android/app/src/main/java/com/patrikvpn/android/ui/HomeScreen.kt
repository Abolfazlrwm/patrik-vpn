package com.patrikvpn.android.ui

import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.patrikvpn.android.R
import com.patrikvpn.android.data.SessionState
import com.patrikvpn.android.ui.theme.LocalStatusColors
import com.patrikvpn.android.vpn.Phase
import com.patrikvpn.android.vpn.VpnState
import kotlinx.coroutines.delay

@Composable
fun HomeScreen(vm: MainViewModel, session: SessionState.SignedIn, host: HostActions, onPickServer: () -> Unit) {
    val vpn by vm.vpn.collectAsStateWithLifecycle()
    val settings by vm.settings.collectAsStateWithLifecycle()
    val servers by vm.servers.collectAsStateWithLifecycle()
    val latency by vm.latency.collectAsStateWithLifecycle()
    val locale = currentLocale()
    val context = LocalContext.current
    val now by produceState(System.currentTimeMillis(), vpn.phase) {
        while (true) {
            value = System.currentTimeMillis()
            delay(1_000)
        }
    }
    val selected = servers.firstOrNull { it.id == settings.selectedServerId }

    Column(
        modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        if (!session.user.emailVerified) {
            Banner(stringResource(R.string.verify_email_banner), BannerKind.WARNING) {
                TextButton(onClick = vm::resendVerification) { Text(stringResource(R.string.resend)) }
            }
        }
        if (session.offline) Banner(stringResource(R.string.offline_banner), BannerKind.INFO)
        if (!vpn.networkAvailable && vpn.active) Banner(stringResource(R.string.waiting_for_network), BannerKind.WARNING)

        Spacer(Modifier.height(8.dp))
        ConnectButton(vpn) {
            if (vpn.active || vpn.phase == Phase.DISCONNECTING) vm.disconnect() else host.connect(settings.selectedServerId)
        }
        Text(
            text = stringResource(phaseLabel(vpn.phase)),
            style = MaterialTheme.typography.headlineSmall,
            fontWeight = FontWeight.SemiBold,
            color = phaseColor(vpn.phase),
        )
        val error = vpn.error
        val trying = vpn.server
        val detail = when {
            vpn.phase == Phase.ERROR && error != null -> Messages.error(context, error.code, error.message)
            vpn.retryInSeconds > 0 -> stringResource(R.string.retry_in, Format.number(vpn.retryInSeconds.toLong(), locale))
            vpn.candidates > 1 && trying != null && vpn.phase != Phase.CONNECTED -> stringResource(
                R.string.trying_server,
                Format.serverLabel(trying.name, trying.city, trying.countryCode),
                Format.number(vpn.attempt.toLong(), locale),
                Format.number(vpn.candidates.toLong(), locale),
            )
            vpn.phase == Phase.DISCONNECTED -> stringResource(R.string.not_protected)
            else -> null
        }
        if (detail != null) {
            Text(detail, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, textAlign = TextAlign.Center)
        }

        // Server selection card.
        val shown = vpn.server
        val title = when {
            shown != null && vpn.phase != Phase.DISCONNECTED -> Format.serverLabel(shown.name, shown.city, shown.countryCode)
            selected != null -> Format.serverLabel(selected.name, selected.city, selected.countryCode)
            else -> stringResource(R.string.automatic_server)
        }
        val flag = (shown?.countryCode ?: selected?.countryCode)?.let { Format.flag(it) } ?: "⚡"
        val subtitle = when {
            shown != null && vpn.phase == Phase.CONNECTED -> stringResource(R.string.protocol_wireguard)
            selected != null -> stringResource(R.string.change_server)
            else -> stringResource(R.string.automatic_server_hint)
        }
        Surface(
            shape = RoundedCornerShape(16.dp),
            color = MaterialTheme.colorScheme.surfaceContainer,
            modifier = Modifier.fillMaxWidth().clickable(role = Role.Button, onClick = onPickServer),
        ) {
            Row(Modifier.padding(16.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(flag, style = MaterialTheme.typography.headlineSmall)
                Spacer(Modifier.width(14.dp))
                Column(Modifier.weight(1f)) {
                    Text(title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                    Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, contentDescription = stringResource(R.string.change_server))
            }
        }

        // Live statistics (local counters from the tunnel).
        val connected = vpn.phase == Phase.CONNECTED
        val stats = vpn.stats
        val dash = "—"
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
            StatTile(stringResource(R.string.download), if (connected) Format.rate(stats.rxRate, locale) else dash, Modifier.weight(1f))
            StatTile(stringResource(R.string.upload), if (connected) Format.rate(stats.txRate, locale) else dash, Modifier.weight(1f))
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
            StatTile(
                stringResource(R.string.session_time),
                if (connected && stats.connectedAt > 0) Format.duration(now - stats.connectedAt, locale) else dash,
                Modifier.weight(1f),
            )
            StatTile(
                stringResource(R.string.session_traffic),
                if (connected) Format.bytes(stats.rxBytes + stats.txBytes, locale) else dash,
                Modifier.weight(1f),
            )
        }
        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
            val serverLatency = vpn.latencyMs ?: (selected?.id ?: vpn.server?.id)?.let { latency[it]?.rttMs }
            StatTile(stringResource(R.string.latency), Format.latency(serverLatency, locale), Modifier.weight(1f))
            val handshakeAge = if (connected && stats.lastHandshakeAt > 0) (now - stats.lastHandshakeAt).coerceAtLeast(0) / 1000 else null
            StatTile(
                stringResource(R.string.last_handshake),
                handshakeAge?.let { stringResource(R.string.seconds_ago, Format.number(it, locale)) } ?: dash,
                Modifier.weight(1f),
            )
        }
        Text(
            stringResource(R.string.stats_local_note),
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.Center,
        )
    }
}

@Composable
private fun ConnectButton(vpn: VpnState, onClick: () -> Unit) {
    val status = LocalStatusColors.current
    val target = when (vpn.phase) {
        Phase.CONNECTED -> status.ok
        Phase.CONNECTING, Phase.RECONNECTING, Phase.DISCONNECTING -> status.warn
        Phase.ERROR -> status.danger
        Phase.DISCONNECTED -> MaterialTheme.colorScheme.primary
    }
    val color by animateColorAsState(target, label = "connect-color")
    val busy = vpn.phase == Phase.CONNECTING || vpn.phase == Phase.RECONNECTING || vpn.phase == Phase.DISCONNECTING
    val actionLabel = stringResource(
        when {
            vpn.phase == Phase.CONNECTED -> R.string.disconnect
            busy -> R.string.cancel
            else -> R.string.connect
        },
    )
    val stateText = stringResource(phaseLabel(vpn.phase))
    Box(contentAlignment = Alignment.Center, modifier = Modifier.size(200.dp)) {
        if (busy) {
            CircularProgressIndicator(modifier = Modifier.size(200.dp), color = color, strokeWidth = 4.dp)
        }
        Surface(
            onClick = onClick,
            shape = CircleShape,
            color = color.copy(alpha = 0.16f),
            border = BorderStroke(2.dp, color),
            modifier = Modifier
                .size(176.dp)
                .semantics {
                    contentDescription = actionLabel
                    stateDescription = stateText
                },
        ) {
            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
                Icon(
                    painter = painterResource(if (vpn.phase == Phase.CONNECTED) R.drawable.ic_shield else R.drawable.ic_shield_off),
                    contentDescription = null,
                    tint = color,
                    modifier = Modifier.size(64.dp),
                )
                Spacer(Modifier.height(8.dp))
                Text(actionLabel, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold, color = color)
            }
        }
    }
}

fun phaseLabel(phase: Phase): Int = when (phase) {
    Phase.CONNECTED -> R.string.state_connected
    Phase.CONNECTING -> R.string.state_connecting
    Phase.RECONNECTING -> R.string.state_reconnecting
    Phase.DISCONNECTING -> R.string.state_disconnecting
    Phase.ERROR -> R.string.state_failed
    Phase.DISCONNECTED -> R.string.state_disconnected
}

@Composable
fun phaseColor(phase: Phase): Color {
    val status = LocalStatusColors.current
    return when (phase) {
        Phase.CONNECTED -> status.ok
        Phase.CONNECTING, Phase.RECONNECTING, Phase.DISCONNECTING -> status.warn
        Phase.ERROR -> status.danger
        Phase.DISCONNECTED -> MaterialTheme.colorScheme.onSurfaceVariant
    }
}
