package com.patrikvpn.android.ui

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.outlined.Star
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import com.patrikvpn.android.R
import com.patrikvpn.android.data.Latency
import com.patrikvpn.android.data.Server
import com.patrikvpn.android.ui.theme.LocalStatusColors
import java.util.Locale

@Composable
fun ServersScreen(vm: MainViewModel, onSelected: () -> Unit) {
    val servers by vm.servers.collectAsStateWithLifecycle()
    val latency by vm.latency.collectAsStateWithLifecycle()
    val settings by vm.settings.collectAsStateWithLifecycle()
    val measuring by vm.measuring.collectAsStateWithLifecycle()
    val vpn by vm.vpn.collectAsStateWithLifecycle()
    var query by rememberSaveable { mutableStateOf("") }
    val locale = currentLocale()

    LaunchedEffect(Unit) {
        if (servers.isEmpty() || latency.isEmpty()) vm.refreshServers(measure = true)
    }

    val q = query.trim().lowercase(locale)
    val matches = servers.filter { s ->
        q.isEmpty() || s.name.lowercase(locale).contains(q) || s.city.lowercase(locale).contains(q) ||
            s.countryCode.lowercase(Locale.ROOT) == q || Format.country(s.countryCode, locale).lowercase(locale).contains(q)
    }
    val favorites = matches.filter { it.id in settings.favorites }
    val recents = settings.recents.mapNotNull { id -> matches.firstOrNull { it.id == id } }.filter { it.id !in settings.favorites }
    val byCountry = matches.groupBy { it.countryCode.uppercase(Locale.ROOT) }.toSortedMap(compareBy { Format.country(it, locale) })

    fun choose(id: String?) {
        vm.selectServer(id)
        onSelected()
    }

    Column(Modifier.fillMaxSize()) {
        ScreenHeader(stringResource(R.string.servers_title)) {
            if (measuring) {
                CircularProgressIndicator(modifier = Modifier.padding(12.dp).size(24.dp), strokeWidth = 2.dp)
            } else {
                IconButton(onClick = { vm.refreshServers(measure = true) }) {
                    Icon(Icons.Filled.Refresh, contentDescription = stringResource(R.string.refresh_latency))
                }
            }
        }
        OutlinedTextField(
            value = query,
            onValueChange = { query = it },
            placeholder = { Text(stringResource(R.string.search_servers)) },
            leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null) },
            trailingIcon = if (query.isNotEmpty()) {
                {
                    IconButton(onClick = { query = "" }) { Icon(Icons.Filled.Clear, contentDescription = stringResource(R.string.clear)) }
                }
            } else {
                null
            },
            singleLine = true,
            modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp),
        )
        if (vpn.active) {
            Text(
                stringResource(R.string.latency_while_connected),
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(horizontal = 20.dp, vertical = 6.dp),
            )
        }
        LazyColumn(
            contentPadding = PaddingValues(16.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
            modifier = Modifier.fillMaxSize(),
        ) {
            item(key = "auto") {
                ServerRowShell(
                    selected = settings.selectedServerId == null,
                    enabled = true,
                    onClick = { choose(null) },
                    leading = "⚡",
                    title = stringResource(R.string.automatic_server),
                    subtitle = stringResource(R.string.automatic_server_hint),
                    trailing = {},
                )
            }
            if (favorites.isNotEmpty()) {
                item(key = "h-fav") { SectionLabel(stringResource(R.string.favorites)) }
                items(favorites, key = { "fav-" + it.id }) { s ->
                    ServerRow(s, latency[s.id], true, settings.selectedServerId == s.id, locale, { choose(s.id) }, { vm.toggleFavorite(s.id) })
                }
            }
            if (recents.isNotEmpty() && q.isEmpty()) {
                item(key = "h-recent") { SectionLabel(stringResource(R.string.recent)) }
                items(recents, key = { "recent-" + it.id }) { s ->
                    ServerRow(s, latency[s.id], false, settings.selectedServerId == s.id, locale, { choose(s.id) }, { vm.toggleFavorite(s.id) })
                }
            }
            byCountry.forEach { (code, list) ->
                item(key = "h-$code") { SectionLabel("${Format.flag(code)}  ${Format.country(code, locale)}") }
                items(list.sortedBy { it.city.ifBlank { it.name } }, key = { it.id }) { s ->
                    ServerRow(s, latency[s.id], s.id in settings.favorites, settings.selectedServerId == s.id, locale, { choose(s.id) }, { vm.toggleFavorite(s.id) })
                }
            }
            if (matches.isEmpty()) {
                item(key = "empty") { EmptyState(stringResource(if (servers.isEmpty()) R.string.no_servers else R.string.no_matches)) }
            }
        }
    }
}

@Composable
private fun SectionLabel(text: String) {
    Text(
        text,
        style = MaterialTheme.typography.labelLarge,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(top = 10.dp, bottom = 2.dp, start = 4.dp),
    )
}

@Composable
private fun ServerRow(
    server: Server,
    latency: Latency?,
    favorite: Boolean,
    selected: Boolean,
    locale: Locale,
    onClick: () -> Unit,
    onToggleFavorite: () -> Unit,
) {
    val status = LocalStatusColors.current
    val subtitle = buildList {
        when (server.status) {
            "online" -> add(stringResource(R.string.load_percent, Format.percent(server.loadPercent, locale)))
            "maintenance" -> add(stringResource(R.string.server_maintenance))
            else -> add(stringResource(R.string.server_offline))
        }
        if (server.premium) add(stringResource(R.string.premium))
    }.joinToString(" · ")
    ServerRowShell(
        selected = selected,
        enabled = server.online,
        onClick = onClick,
        leading = Format.flag(server.countryCode),
        title = server.city.ifBlank { server.name },
        subtitle = subtitle,
    ) {
        val latencyText = when {
            latency == null -> "—"
            latency.failed -> stringResource(R.string.unreachable)
            else -> Format.latency(latency.rttMs, locale)
        }
        val latencyColor = when {
            latency == null -> MaterialTheme.colorScheme.onSurfaceVariant
            latency.failed -> status.danger
            (latency.rttMs ?: 0.0) < 80 -> status.ok
            (latency.rttMs ?: 0.0) < 180 -> status.warn
            else -> status.danger
        }
        Text(latencyText, style = MaterialTheme.typography.labelLarge, color = latencyColor)
        IconButton(onClick = onToggleFavorite) {
            Icon(
                imageVector = if (favorite) Icons.Filled.Star else Icons.Outlined.Star,
                contentDescription = stringResource(if (favorite) R.string.unfavorite else R.string.favorite),
                tint = if (favorite) status.warn else MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

@Composable
private fun ServerRowShell(
    selected: Boolean,
    enabled: Boolean,
    onClick: () -> Unit,
    leading: String,
    title: String,
    subtitle: String,
    trailing: @Composable () -> Unit,
) {
    Surface(
        shape = RoundedCornerShape(14.dp),
        color = if (selected) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceContainer,
        modifier = Modifier.fillMaxWidth().clickable(enabled = enabled, role = Role.RadioButton, onClick = onClick),
    ) {
        Row(Modifier.padding(horizontal = 14.dp, vertical = 10.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(leading, style = MaterialTheme.typography.titleLarge)
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                Text(
                    title,
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = FontWeight.Medium,
                    color = if (enabled) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            if (selected) {
                Icon(Icons.Filled.Check, contentDescription = stringResource(R.string.server_selected), tint = MaterialTheme.colorScheme.primary)
                Spacer(Modifier.width(4.dp))
            }
            trailing()
        }
    }
}
