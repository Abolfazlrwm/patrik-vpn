package com.patrikvpn.android.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.patrikvpn.android.R
import com.patrikvpn.android.ui.theme.LocalStatusColors
import com.patrikvpn.android.vpn.Phase

/** Connection and environment checks; the copyable report never contains keys or tokens. */
@Composable
fun DiagnosticsScreen(vm: MainViewModel, host: HostActions, onBack: () -> Unit) {
    val diagnostics by vm.diagnostics.collectAsStateWithLifecycle()
    val running by vm.diagnosticsRunning.collectAsStateWithLifecycle()
    val vpn by vm.vpn.collectAsStateWithLifecycle()
    val locale = currentLocale()
    val context = LocalContext.current
    val status = LocalStatusColors.current
    val yes = stringResource(R.string.yes)
    val no = stringResource(R.string.no)
    val unknown = stringResource(R.string.unknown)

    LaunchedEffect(Unit) { vm.runDiagnostics() }

    fun flag(value: Boolean?) = when (value) {
        true -> yes
        false -> no
        null -> unknown
    }

    val d = diagnostics
    val lines = buildList {
        add("PATRIK VPN Android ${vm.appVersion}")
        add("state=${vpn.phase.name.lowercase()} server=${vpn.server?.name ?: "-"} endpoint=${vpn.details?.endpoint ?: "-"}")
        vpn.details?.let { add("addresses=${it.addresses.joinToString()} dns=${it.dns.joinToString()} mtu=${it.mtu} routes=${it.routes} split=${it.splitMode.name.lowercase()}(${it.splitApps})") }
        add("rx=${vpn.stats.rxBytes} tx=${vpn.stats.txBytes} handshake=${vpn.stats.lastHandshakeAt}")
        vpn.error?.let { add("error=${it.code} ${it.message}") }
        if (d != null) {
            add("api=${if (d.apiReachable) "ok ${d.apiLatencyMs}ms" else "unreachable ${d.apiError?.code}"} servers=${d.serversOnline}/${d.serversTotal}")
            add("dns_probe=${d.dnsProbe?.let { if (it.ok) "ok ${it.rttMs}ms" else "fail ${it.error ?: it.rcode}" } ?: "n/a"}")
            add("always_on=${d.alwaysOn} lockdown=${d.lockdown} private_dns=${d.privateDns} network=${d.network}")
            add("wireguard_backend=${d.backendVersion} vpn_permission=${d.vpnPermission}")
        }
    }

    Column(
        modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        ScreenHeader(stringResource(R.string.diagnostics), onBack = onBack)

        SectionCard(stringResource(R.string.tunnel)) {
            InfoRow(stringResource(R.string.status), stringResource(phaseLabel(vpn.phase)), phaseColor(vpn.phase))
            val details = vpn.details
            if (details != null && vpn.phase == Phase.CONNECTED) {
                InfoRow(stringResource(R.string.endpoint), details.endpoint)
                InfoRow(stringResource(R.string.tunnel_addresses), details.addresses.joinToString())
                InfoRow(stringResource(R.string.dns), details.dns.joinToString())
                InfoRow(stringResource(R.string.mtu), Format.number(details.mtu.toLong(), locale))
                InfoRow(stringResource(R.string.routes), Format.number(details.routes.toLong(), locale))
                InfoRow(stringResource(R.string.received), Format.bytes(vpn.stats.rxBytes, locale))
                InfoRow(stringResource(R.string.sent), Format.bytes(vpn.stats.txBytes, locale))
            }
            vpn.error?.let { InfoRow(stringResource(R.string.last_error), Messages.error(context, it.code, it.message), status.danger) }
        }

        SectionCard(stringResource(R.string.checks)) {
            if (d == null) {
                Text(stringResource(R.string.running_checks), style = MaterialTheme.typography.bodyMedium)
            } else {
                InfoRow(
                    stringResource(R.string.api_reachable),
                    if (d.apiReachable) Format.latency(d.apiLatencyMs?.toDouble(), locale) else no,
                    if (d.apiReachable) status.ok else status.danger,
                )
                if (d.serversTotal != null) {
                    InfoRow(
                        stringResource(R.string.servers_online),
                        stringResource(R.string.x_of_y, Format.number((d.serversOnline ?: 0).toLong(), locale), Format.number(d.serversTotal.toLong(), locale)),
                    )
                }
                val probe = d.dnsProbe
                InfoRow(
                    stringResource(R.string.dns_probe),
                    when {
                        probe == null -> stringResource(R.string.connect_first)
                        probe.ok -> Format.latency(probe.rttMs.toDouble(), locale)
                        else -> no
                    },
                    when {
                        probe == null -> MaterialTheme.colorScheme.onSurfaceVariant
                        probe.ok -> status.ok
                        else -> status.danger
                    },
                )
                InfoRow(stringResource(R.string.vpn_permission), flag(d.vpnPermission))
                InfoRow(stringResource(R.string.always_on), flag(d.alwaysOn))
                InfoRow(stringResource(R.string.block_without_vpn), flag(d.lockdown))
                InfoRow(stringResource(R.string.private_dns), d.privateDns)
                InfoRow(stringResource(R.string.network), d.network)
                InfoRow(stringResource(R.string.wireguard_backend), d.backendVersion)
            }
            Text(stringResource(R.string.private_dns_note), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }

        Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
            Button(onClick = vm::runDiagnostics, enabled = !running, modifier = Modifier.weight(1f)) {
                Text(stringResource(if (running) R.string.running_checks else R.string.run_again))
            }
            OutlinedButton(
                onClick = { host.copyToClipboard("PATRIK VPN diagnostics", lines.joinToString("\n")) },
                modifier = Modifier.weight(1f),
            ) {
                Text(stringResource(R.string.copy_report))
            }
        }
    }
}
