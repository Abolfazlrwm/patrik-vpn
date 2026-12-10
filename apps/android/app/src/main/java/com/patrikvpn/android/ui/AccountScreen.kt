package com.patrikvpn.android.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Delete
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.patrikvpn.android.BuildConfig
import com.patrikvpn.android.R
import com.patrikvpn.android.data.Device
import com.patrikvpn.android.data.SessionState
import com.patrikvpn.android.ui.theme.LocalStatusColors

@Composable
fun AccountScreen(vm: MainViewModel, session: SessionState.SignedIn, host: HostActions) {
    val account by vm.account.collectAsStateWithLifecycle()
    val settings by vm.settings.collectAsStateWithLifecycle()
    val locale = currentLocale()
    val context = LocalContext.current
    val status = LocalStatusColors.current
    var revoke by remember { mutableStateOf<Device?>(null) }
    var confirmRotate by remember { mutableStateOf(false) }
    var confirmLogout by remember { mutableStateOf(false) }

    LaunchedEffect(Unit) { vm.loadAccount() }

    Column(
        modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        ScreenHeader(stringResource(R.string.account_title)) {
            IconButton(onClick = vm::loadAccount, enabled = !account.loading) {
                Icon(Icons.Filled.Refresh, contentDescription = stringResource(R.string.refresh))
            }
        }
        account.error?.let { Banner(Messages.error(context, it.code, it.message), BannerKind.ERROR) }

        val profile = account.profile
        SectionCard(stringResource(R.string.profile)) {
            InfoRow(stringResource(R.string.email), profile?.email ?: session.user.email)
            val verified = profile?.emailVerified ?: session.user.emailVerified
            InfoRow(
                stringResource(R.string.email_status),
                stringResource(if (verified) R.string.verified else R.string.not_verified),
                if (verified) status.ok else status.warn,
            )
            if (!verified) {
                TextButton(onClick = vm::resendVerification) { Text(stringResource(R.string.resend_verification)) }
            }
            val mfa = profile?.mfaEnabled ?: session.user.mfaEnabled
            InfoRow(stringResource(R.string.two_factor), stringResource(if (mfa) R.string.enabled else R.string.disabled), if (mfa) status.ok else status.warn)
            OutlinedButton(onClick = { host.openUrl(BuildConfig.WEB_BASE_URL + "/dashboard/security") }, modifier = Modifier.fillMaxWidth()) {
                Text(stringResource(R.string.manage_security_web))
            }
        }

        val sub = account.subscription
        val ent = sub?.entitlements ?: profile?.entitlements
        SectionCard(stringResource(R.string.subscription)) {
            if (ent == null) {
                Text(stringResource(if (account.loading) R.string.loading else R.string.unavailable), style = MaterialTheme.typography.bodyMedium)
            } else {
                InfoRow(stringResource(R.string.plan), ent.planName.ifBlank { ent.planId })
                InfoRow(stringResource(R.string.subscription_status), ent.status.ifBlank { "—" })
                if (ent.periodEnd != null) {
                    InfoRow(
                        stringResource(if (ent.cancelAtPeriodEnd) R.string.ends_on else R.string.renews_on),
                        Format.date(ent.periodEnd, locale),
                    )
                }
                InfoRow(
                    stringResource(R.string.devices_used),
                    stringResource(R.string.x_of_y, Format.number(ent.activeDevices.toLong(), locale), Format.number(ent.deviceLimit.toLong(), locale)),
                )
                val limit = ent.dataLimitBytes
                if (limit != null && limit > 0) {
                    InfoRow(
                        stringResource(R.string.data_used),
                        stringResource(R.string.x_of_y, Format.bytes(ent.usedBytes, locale), Format.bytes(limit, locale)),
                    )
                    LinearProgressIndicator(
                        progress = { (ent.usedBytes.toFloat() / limit.toFloat()).coerceIn(0f, 1f) },
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else {
                    InfoRow(stringResource(R.string.data_used), stringResource(R.string.unlimited))
                }
            }
            OutlinedButton(onClick = { host.openUrl(BuildConfig.WEB_BASE_URL + "/dashboard/subscription") }, modifier = Modifier.fillMaxWidth()) {
                Text(stringResource(R.string.manage_subscription_web))
            }
        }

        SectionCard(stringResource(R.string.devices)) {
            if (account.devices.isEmpty()) {
                Text(stringResource(if (account.loading) R.string.loading else R.string.no_devices), style = MaterialTheme.typography.bodyMedium)
            }
            account.devices.forEach { device ->
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
                    Column(Modifier.weight(1f)) {
                        Text(device.name, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium)
                        val seen = device.lastSeenAt?.let { Format.date(it, locale) } ?: "—"
                        Text(
                            if (device.current) stringResource(R.string.this_device) else stringResource(R.string.last_seen, seen),
                            style = MaterialTheme.typography.bodySmall,
                            color = if (device.current) status.ok else MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    if (!device.current) {
                        IconButton(onClick = { revoke = device }) {
                            Icon(Icons.Filled.Delete, contentDescription = stringResource(R.string.revoke_device))
                        }
                    }
                }
            }
        }

        SectionCard(stringResource(R.string.device_key)) {
            InfoRow(
                stringResource(R.string.key_rotation),
                if (settings.keyRotationHours > 0) {
                    stringResource(R.string.every_n_days, Format.number((settings.keyRotationHours / 24).toLong().coerceAtLeast(1), locale))
                } else {
                    stringResource(R.string.disabled)
                },
            )
            Text(stringResource(R.string.key_rotation_desc), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            OutlinedButton(onClick = { confirmRotate = true }, modifier = Modifier.fillMaxWidth()) {
                Text(stringResource(R.string.rotate_key))
            }
        }

        Button(
            onClick = { confirmLogout = true },
            colors = ButtonDefaults.buttonColors(containerColor = MaterialTheme.colorScheme.errorContainer, contentColor = MaterialTheme.colorScheme.onErrorContainer),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Text(stringResource(R.string.sign_out))
        }
    }

    revoke?.let { device ->
        ConfirmDialog(
            title = stringResource(R.string.revoke_device),
            text = stringResource(R.string.revoke_device_confirm, device.name),
            confirm = stringResource(R.string.revoke),
            onConfirm = {
                vm.revokeDevice(device.id)
                revoke = null
            },
            onDismiss = { revoke = null },
        )
    }
    if (confirmRotate) {
        ConfirmDialog(
            title = stringResource(R.string.rotate_key),
            text = stringResource(R.string.rotate_key_confirm),
            confirm = stringResource(R.string.rotate),
            onConfirm = {
                vm.rotateKey()
                confirmRotate = false
            },
            onDismiss = { confirmRotate = false },
        )
    }
    if (confirmLogout) {
        ConfirmDialog(
            title = stringResource(R.string.sign_out),
            text = stringResource(R.string.sign_out_confirm),
            confirm = stringResource(R.string.sign_out),
            onConfirm = {
                confirmLogout = false
                vm.logout()
            },
            onDismiss = { confirmLogout = false },
        )
    }
}

@Composable
fun ConfirmDialog(title: String, text: String, confirm: String, onConfirm: () -> Unit, onDismiss: () -> Unit) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = { Text(text) },
        confirmButton = { TextButton(onClick = onConfirm) { Text(confirm) } },
        dismissButton = { TextButton(onClick = onDismiss) { Text(stringResource(R.string.cancel)) } },
    )
}
