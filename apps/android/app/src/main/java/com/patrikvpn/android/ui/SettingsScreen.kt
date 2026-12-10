package com.patrikvpn.android.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.patrikvpn.android.R
import com.patrikvpn.android.data.PrivacyMode
import com.patrikvpn.android.data.SplitMode
import com.patrikvpn.android.data.ThemeMode
import com.patrikvpn.android.ui.theme.LocalStatusColors
import com.patrikvpn.android.vpn.Phase
import com.patrikvpn.android.vpn.TunnelController

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SettingsScreen(vm: MainViewModel, host: HostActions, onOpenDiagnostics: () -> Unit, onPickApps: () -> Unit) {
    val settings by vm.settings.collectAsStateWithLifecycle()
    val policy by vm.policy.collectAsStateWithLifecycle()
    val protocols by vm.protocols.collectAsStateWithLifecycle()
    val vpn by vm.vpn.collectAsStateWithLifecycle()
    val status = LocalStatusColors.current
    var killSwitch by remember { mutableStateOf<Pair<Boolean?, Boolean?>?>(null) }

    LaunchedEffect(Unit) { if (policy == null) vm.loadPolicy() }
    // The system lockdown state is only readable while our VPN service runs.
    LaunchedEffect(vpn.phase) {
        killSwitch = if (vpn.phase == Phase.CONNECTED) vm.systemKillSwitch() else null
    }

    Column(
        modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        ScreenHeader(stringResource(R.string.settings_title))
        if (vpn.active) {
            Banner(stringResource(R.string.applies_next_connection), BannerKind.INFO) {
                TextButton(onClick = vm::reconnect) { Text(stringResource(R.string.reconnect_now)) }
            }
        }

        // Privacy modes come from the API so every platform applies the same settings.
        SectionCard(stringResource(R.string.privacy_mode)) {
            val modes = policy?.privacyModes.orEmpty()
            if (modes.isEmpty()) {
                Text(stringResource(R.string.privacy_modes_unavailable), style = MaterialTheme.typography.bodySmall)
            }
            modes.forEach { mode ->
                PrivacyModeCard(mode, selected = settings.privacyMode == mode.id) { vm.applyPrivacyMode(mode) }
            }
            Text(stringResource(R.string.privacy_mode_android_note), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }

        SectionCard(stringResource(R.string.connection)) {
            SettingSwitch(stringResource(R.string.auto_reconnect), stringResource(R.string.auto_reconnect_desc), settings.autoReconnect) { on ->
                vm.updateSettings { it.copy(autoReconnect = on, privacyMode = "custom") }
            }
            SettingSwitch(stringResource(R.string.connect_on_boot), stringResource(R.string.connect_on_boot_desc), settings.autoConnectOnBoot) { on ->
                vm.updateSettings { it.copy(autoConnectOnBoot = on) }
            }
            Text(stringResource(R.string.protocol), style = MaterialTheme.typography.bodyLarge)
            val list = protocols.ifEmpty { null }
            if (list == null) {
                Text(stringResource(R.string.protocol_wireguard), style = MaterialTheme.typography.bodyMedium)
            } else {
                list.forEach { p ->
                    val supported = p.id == TunnelController.PROTOCOL
                    InfoRow(
                        p.name,
                        stringResource(if (supported) R.string.protocol_in_use else R.string.protocol_not_on_android),
                        if (supported) status.ok else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            Text(stringResource(R.string.multihop_android_note), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }

        SectionCard(stringResource(R.string.network_protection)) {
            SettingSwitch(stringResource(R.string.block_ipv6), stringResource(R.string.block_ipv6_desc), settings.blockIpv6Leaks) { on ->
                vm.updateSettings { it.copy(blockIpv6Leaks = on, privacyMode = "custom") }
            }
            SettingSwitch(stringResource(R.string.allow_lan), stringResource(R.string.allow_lan_desc), settings.allowLan) { on ->
                vm.updateSettings { it.copy(allowLan = on, privacyMode = "custom") }
            }
            InfoRow(stringResource(R.string.dns), stringResource(R.string.dns_tunnel_only))
        }

        SectionCard(stringResource(R.string.kill_switch)) {
            val (alwaysOn, lockdown) = killSwitch ?: (null to null)
            val value = when {
                vpn.phase != Phase.CONNECTED -> stringResource(R.string.kill_switch_unknown)
                lockdown == true -> stringResource(R.string.kill_switch_on)
                alwaysOn == true -> stringResource(R.string.kill_switch_always_on_only)
                alwaysOn == false -> stringResource(R.string.kill_switch_off)
                else -> stringResource(R.string.kill_switch_unknown)
            }
            InfoRow(stringResource(R.string.status), value, if (lockdown == true) status.ok else status.warn)
            Text(stringResource(R.string.kill_switch_android), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            OutlinedButton(onClick = host::openVpnSettings, modifier = Modifier.fillMaxWidth()) {
                Text(stringResource(R.string.open_vpn_settings))
            }
        }

        SectionCard(stringResource(R.string.split_tunneling)) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                SplitMode.entries.forEach { mode ->
                    FilterChip(
                        selected = settings.splitMode == mode,
                        onClick = { vm.updateSettings { it.copy(splitMode = mode) } },
                        label = {
                            Text(
                                stringResource(
                                    when (mode) {
                                        SplitMode.OFF -> R.string.split_off
                                        SplitMode.EXCLUDE -> R.string.split_exclude
                                        SplitMode.INCLUDE -> R.string.split_include
                                    },
                                ),
                            )
                        },
                    )
                }
            }
            Text(
                stringResource(
                    when (settings.splitMode) {
                        SplitMode.OFF -> R.string.split_off_desc
                        SplitMode.EXCLUDE -> R.string.split_exclude_desc
                        SplitMode.INCLUDE -> R.string.split_include_desc
                    },
                ),
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (settings.splitMode != SplitMode.OFF) {
                OutlinedButton(onClick = onPickApps, modifier = Modifier.fillMaxWidth()) {
                    Text(stringResource(R.string.choose_apps, Format.number(settings.splitApps.size.toLong(), currentLocale())))
                }
            }
        }

        SectionCard(stringResource(R.string.appearance)) {
            Text(stringResource(R.string.theme), style = MaterialTheme.typography.bodyLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                ThemeMode.entries.forEach { mode ->
                    FilterChip(
                        selected = settings.theme == mode,
                        onClick = { vm.updateSettings { it.copy(theme = mode) } },
                        label = {
                            Text(
                                stringResource(
                                    when (mode) {
                                        ThemeMode.DARK -> R.string.theme_dark
                                        ThemeMode.LIGHT -> R.string.theme_light
                                        ThemeMode.SYSTEM -> R.string.theme_system
                                    },
                                ),
                            )
                        },
                    )
                }
            }
            Text(stringResource(R.string.language), style = MaterialTheme.typography.bodyLarge)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                listOf("" to R.string.language_system, "en" to R.string.language_en, "fa" to R.string.language_fa).forEach { (tag, label) ->
                    FilterChip(
                        selected = settings.language == tag,
                        onClick = {
                            vm.setLanguage(tag)
                            host.languageChanged()
                        },
                        label = { Text(stringResource(label)) },
                    )
                }
            }
            SettingSwitch(stringResource(R.string.notifications), stringResource(R.string.notifications_desc), settings.notifications) { on ->
                vm.updateSettings { it.copy(notifications = on) }
            }
        }

        SectionCard(stringResource(R.string.support)) {
            OutlinedButton(onClick = onOpenDiagnostics, modifier = Modifier.fillMaxWidth()) {
                Text(stringResource(R.string.diagnostics))
            }
            InfoRow(stringResource(R.string.version), vm.appVersion)
        }
    }
}

@Composable
private fun PrivacyModeCard(mode: PrivacyMode, selected: Boolean, onSelect: () -> Unit) {
    val title = when (mode.id) {
        "standard" -> stringResource(R.string.mode_standard)
        "enhanced" -> stringResource(R.string.mode_enhanced)
        "maximum" -> stringResource(R.string.mode_maximum)
        else -> mode.name
    }
    val description = when (mode.id) {
        "standard" -> stringResource(R.string.mode_standard_android)
        "enhanced" -> stringResource(R.string.mode_enhanced_android)
        "maximum" -> stringResource(R.string.mode_maximum_android)
        else -> mode.description
    }
    Surface(
        onClick = onSelect,
        shape = RoundedCornerShape(12.dp),
        color = if (selected) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceContainerHigh,
        border = if (selected) BorderStroke(1.dp, MaterialTheme.colorScheme.primary) else null,
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(Modifier.padding(12.dp)) {
            Text(title, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.SemiBold)
            Text(description, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}
