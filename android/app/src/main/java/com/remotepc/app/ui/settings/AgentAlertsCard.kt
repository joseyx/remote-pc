package com.remotepc.app.ui.settings

import android.Manifest
import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import com.remotepc.app.agents.AgentNotifier
import com.remotepc.app.agents.AgentWatchService
import com.remotepc.app.data.network.AppConfig
import com.remotepc.app.ui.theme.TerminalAccent
import com.remotepc.app.ui.theme.TerminalSurfaceVariant
import com.remotepc.app.ui.theme.TerminalText
import com.remotepc.app.ui.theme.TerminalTextMuted
import com.remotepc.app.ui.theme.TerminalAmberBright

/**
 * Turns the agent alerts on and off, and asks for what they need to reach you: permission to post
 * notifications and, so the connection survives the phone's sleep, no battery optimization.
 *
 * [beforeEnable] saves the connection fields, so the watch connects to what the screen shows.
 */
@Composable
fun AgentAlertsCard(config: AppConfig, beforeEnable: () -> Unit) {
    val context = LocalContext.current
    var enabled by remember { mutableStateOf(config.agentAlerts) }
    var canNotify by remember { mutableStateOf(AgentNotifier.notificationsAllowed(context)) }
    var unrestricted by remember { mutableStateOf(ignoresBatteryOptimizations(context)) }

    // The "Turn off" action of the watch's notification changes the setting while this shows.
    DisposableEffect(config) {
        val stopWatching = config.watchAgentAlerts { enabled = it }
        onDispose { stopWatching() }
    }

    // Read both again when the user comes back from a system dialog or settings page.
    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                canNotify = AgentNotifier.notificationsAllowed(context)
                unrestricted = ignoresBatteryOptimizations(context)
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    val askNotifications = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        canNotify = AgentNotifier.notificationsAllowed(context)
    }

    fun setEnabled(on: Boolean) {
        enabled = on
        config.agentAlerts = on
        if (on) {
            beforeEnable()
            if (!canNotify && Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS)
            }
            AgentWatchService.startIfEnabled(context)
        } else {
            AgentWatchService.stop(context)
        }
    }

    Card(
        colors = CardDefaults.cardColors(containerColor = TerminalSurfaceVariant),
        shape = RoundedCornerShape(12.dp),
        modifier = Modifier.fillMaxWidth()
    ) {
        Column(modifier = Modifier.padding(14.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        text = "Agent alerts",
                        style = MaterialTheme.typography.titleSmall,
                        color = TerminalText
                    )
                    Spacer(modifier = Modifier.height(4.dp))
                    Text(
                        text = "Get a notification when an agent needs you, gets stuck or finishes. " +
                            "Orbit keeps a connection to your PC open while this is on.",
                        style = MaterialTheme.typography.bodySmall,
                        color = TerminalTextMuted
                    )
                }
                Spacer(modifier = Modifier.width(12.dp))
                Switch(
                    checked = enabled,
                    onCheckedChange = { setEnabled(it) },
                    colors = SwitchDefaults.colors(checkedTrackColor = TerminalAccent)
                )
            }

            if (enabled && !canNotify) {
                Warning(
                    text = "Notifications are off for Orbit, so alerts can't show.",
                    action = "Allow",
                    onAction = { openNotificationSettings(context) }
                )
            }
            if (enabled && !unrestricted) {
                Warning(
                    text = "Android may pause alerts while the phone sleeps.",
                    action = "Allow in background",
                    onAction = { askToIgnoreBatteryOptimizations(context) }
                )
            }
            if (enabled) {
                TextButton(onClick = { openNotificationSettings(context) }) {
                    Text("Choose which alerts", color = TerminalAccent)
                }
            }
        }
    }
}

@Composable
private fun Warning(text: String, action: String, onAction: () -> Unit) {
    Spacer(modifier = Modifier.height(8.dp))
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(
            text = text,
            style = MaterialTheme.typography.bodySmall,
            color = TerminalAmberBright,
            modifier = Modifier.weight(1f)
        )
        TextButton(onClick = onAction) {
            Text(action, color = TerminalAccent)
        }
    }
}

private fun ignoresBatteryOptimizations(context: Context): Boolean =
    context.getSystemService(PowerManager::class.java)?.isIgnoringBatteryOptimizations(context.packageName) ?: true

/** Orbit's notification settings: the app switch and one channel per alert kind. */
private fun openNotificationSettings(context: Context) {
    val intent = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS)
        .putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
    try {
        context.startActivity(intent)
    } catch (_: ActivityNotFoundException) {
        context.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${context.packageName}")))
    }
}

// Orbit is sideloaded and keeps its own connection open, which is an accepted case for asking.
@SuppressLint("BatteryLife")
private fun askToIgnoreBatteryOptimizations(context: Context) {
    val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:${context.packageName}"))
    try {
        context.startActivity(intent)
    } catch (_: ActivityNotFoundException) {
        context.startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
    }
}
