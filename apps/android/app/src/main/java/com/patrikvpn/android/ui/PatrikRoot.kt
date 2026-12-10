package com.patrikvpn.android.ui

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.AccountCircle
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.LocationOn
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.patrikvpn.android.R
import com.patrikvpn.android.data.SessionState

private enum class Tab(val label: Int, val icon: ImageVector) {
    HOME(R.string.tab_home, Icons.Filled.Home),
    SERVERS(R.string.tab_servers, Icons.Filled.LocationOn),
    SETTINGS(R.string.tab_settings, Icons.Filled.Settings),
    ACCOUNT(R.string.tab_account, Icons.Filled.AccountCircle),
}

private enum class Overlay { NONE, DIAGNOSTICS, APP_PICKER }

@Composable
fun PatrikRoot(vm: MainViewModel, host: HostActions) {
    val session by vm.session.collectAsStateWithLifecycle()
    when (val s = session) {
        SessionState.Loading -> LoadingBox(stringResource(R.string.loading))
        SessionState.SignedOut -> LoginScreen(vm)
        is SessionState.SignedIn -> MainScaffold(vm, s, host)
    }
}

@Composable
private fun MainScaffold(vm: MainViewModel, session: SessionState.SignedIn, host: HostActions) {
    var tab by rememberSaveable { mutableStateOf(Tab.HOME) }
    var overlay by rememberSaveable { mutableStateOf(Overlay.NONE) }
    val snackbar = remember { SnackbarHostState() }
    val context = LocalContext.current

    LaunchedEffect(Unit) {
        vm.events.collect { event -> snackbar.showSnackbar(eventText(context, event)) }
    }
    BackHandler(enabled = overlay != Overlay.NONE || tab != Tab.HOME) {
        if (overlay != Overlay.NONE) overlay = Overlay.NONE else tab = Tab.HOME
    }

    Scaffold(
        snackbarHost = { SnackbarHost(snackbar) },
        bottomBar = {
            if (overlay == Overlay.NONE) {
                NavigationBar {
                    Tab.entries.forEach { t ->
                        NavigationBarItem(
                            selected = tab == t,
                            onClick = { tab = t },
                            icon = { Icon(t.icon, contentDescription = null) },
                            label = { Text(stringResource(t.label)) },
                        )
                    }
                }
            }
        },
    ) { padding ->
        Box(Modifier.padding(padding).fillMaxSize()) {
            when (overlay) {
                Overlay.DIAGNOSTICS -> DiagnosticsScreen(vm, host, onBack = { overlay = Overlay.NONE })
                Overlay.APP_PICKER -> AppPickerScreen(vm, onBack = { overlay = Overlay.NONE })
                Overlay.NONE -> when (tab) {
                    Tab.HOME -> HomeScreen(vm, session, host, onPickServer = { tab = Tab.SERVERS })
                    Tab.SERVERS -> ServersScreen(vm, onSelected = { tab = Tab.HOME })
                    Tab.SETTINGS -> SettingsScreen(
                        vm = vm,
                        host = host,
                        onOpenDiagnostics = { overlay = Overlay.DIAGNOSTICS },
                        onPickApps = { overlay = Overlay.APP_PICKER },
                    )
                    Tab.ACCOUNT -> AccountScreen(vm, session, host)
                }
            }
        }
    }
}

private fun eventText(context: android.content.Context, event: UiEvent): String = when (event.code) {
    "reset_sent" -> context.getString(R.string.msg_reset_sent)
    "verification_sent" -> context.getString(R.string.msg_verification_sent)
    "device_revoked" -> context.getString(R.string.msg_device_revoked)
    "key_rotated" -> context.getString(R.string.msg_key_rotated)
    else -> Messages.error(context, event.code, event.message)
}
