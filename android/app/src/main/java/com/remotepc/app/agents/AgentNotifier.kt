package com.remotepc.app.agents

import android.annotation.SuppressLint
import android.app.Notification
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Bundle
import androidx.core.app.NotificationChannelCompat
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import com.remotepc.app.MainActivity
import com.remotepc.app.R
import java.time.OffsetDateTime

/** Posts the agent alerts and the ongoing notification of the watch service. */
class AgentNotifier(private val context: Context) {
    companion object {
        const val WATCH_NOTIFICATION_ID = 1
        private const val CHANNEL_WATCH = "agent_watch"
        // Alerts are tagged with their session ID, so each terminal has at most one at a time.
        private const val ALERT_NOTIFICATION_ID = 2
        private const val ALERT_GROUP = "orbit_agent_alerts"
        // The alertEvent an alert announces, so a later watch can tell whether it still holds.
        private const val EXTRA_EVENT = "com.remotepc.app.agents.EVENT"

        fun channelId(kind: AlertKind) = "agent_${kind.state}"

        fun notificationsAllowed(context: Context): Boolean =
            NotificationManagerCompat.from(context).areNotificationsEnabled()
    }

    private val manager = NotificationManagerCompat.from(context)

    fun createChannels() {
        fun alertChannel(kind: AlertKind, importance: Int, description: String) =
            NotificationChannelCompat.Builder(channelId(kind), importance)
                .setName(kind.label)
                .setDescription(description)
                .build()

        manager.createNotificationChannelsCompat(
            listOf(
                alertChannel(
                    AlertKind.NEEDS_YOU, NotificationManagerCompat.IMPORTANCE_HIGH,
                    "An agent asks for permission, asks a question or hit an error",
                ),
                alertChannel(
                    AlertKind.STUCK, NotificationManagerCompat.IMPORTANCE_DEFAULT,
                    "An agent has worked for 15 minutes without progress",
                ),
                alertChannel(
                    AlertKind.DONE, NotificationManagerCompat.IMPORTANCE_DEFAULT,
                    "An agent reported its task done",
                ),
                alertChannel(
                    AlertKind.WAITING, NotificationManagerCompat.IMPORTANCE_DEFAULT,
                    "An agent finished its turn and waits for new instructions",
                ),
                NotificationChannelCompat.Builder(CHANNEL_WATCH, NotificationManagerCompat.IMPORTANCE_LOW)
                    .setName("Watching agents")
                    .setDescription("Shown while Orbit keeps its connection to your PC open")
                    .setShowBadge(false)
                    .build(),
            )
        )
    }

    /** Removes every agent alert, as when the watch moves to another PC. Keeps the ongoing one. */
    fun clearAlerts() {
        context.getSystemService(NotificationManager::class.java)?.activeNotifications
            ?.filter { it.id == ALERT_NOTIFICATION_ID }
            ?.forEach { manager.cancel(it.tag, ALERT_NOTIFICATION_ID) }
    }

    /** Removes the stale alerts, then posts the new ones. */
    @SuppressLint("MissingPermission") // checked by notificationsAllowed
    fun apply(changes: AlertChanges) {
        changes.keepOnly?.let { keep ->
            context.getSystemService(NotificationManager::class.java)?.activeNotifications
                ?.filter { it.id == ALERT_NOTIFICATION_ID && it.tag != null }
                ?.filter { keep[it.tag] == null || keep[it.tag] != it.notification.extras.getString(EXTRA_EVENT) }
                ?.forEach { manager.cancel(it.tag, ALERT_NOTIFICATION_ID) }
        }
        changes.clear.forEach { manager.cancel(it, ALERT_NOTIFICATION_ID) }
        if (changes.post.isEmpty() || !notificationsAllowed(context)) return
        for (alert in changes.post) {
            manager.notify(alert.session.id, ALERT_NOTIFICATION_ID, alertNotification(alert))
        }
    }

    private fun alertNotification(alert: AgentAlert): Notification {
        val text = alertText(alert)
        val builder = NotificationCompat.Builder(context, channelId(alert.kind))
            .setSmallIcon(R.drawable.ic_stat_orbit)
            .setContentTitle(alertTitle(alert))
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setContentIntent(openSessionIntent(alert.session.id, alert.session.name))
            .setAutoCancel(true)
            .setGroup(ALERT_GROUP)
            .addExtras(Bundle().apply { putString(EXTRA_EVENT, alertEvent(alert.session)) })
            .setCategory(
                if (alert.kind == AlertKind.NEEDS_YOU) NotificationCompat.CATEGORY_REMINDER
                else NotificationCompat.CATEGORY_STATUS
            )
        sinceMillis(alert.session.stateSince)?.let { builder.setWhen(it).setShowWhen(true) }
        return builder.build()
    }

    /** The ongoing notification a foreground service must show. */
    fun watchNotification(status: String): Notification =
        NotificationCompat.Builder(context, CHANNEL_WATCH)
            .setSmallIcon(R.drawable.ic_stat_orbit)
            .setContentTitle("Orbit agent alerts")
            .setContentText(status)
            .setOngoing(true)
            .setSilent(true)
            .setShowWhen(false)
            .setContentIntent(openAppIntent())
            .addAction(0, "Turn off", AgentWatchService.turnOffIntent(context))
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .build()

    @SuppressLint("MissingPermission") // checked by notificationsAllowed
    fun updateWatch(status: String) {
        if (notificationsAllowed(context)) manager.notify(WATCH_NOTIFICATION_ID, watchNotification(status))
    }

    private fun openSessionIntent(sessionId: String, sessionName: String): PendingIntent {
        val intent = Intent(context, MainActivity::class.java)
            .setAction(MainActivity.ACTION_OPEN_SESSION)
            .putExtra(MainActivity.EXTRA_SESSION_ID, sessionId)
            .putExtra(MainActivity.EXTRA_SESSION_NAME, sessionName)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        return PendingIntent.getActivity(
            context, sessionId.hashCode(), intent,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
    }

    private fun openAppIntent(): PendingIntent {
        val intent = Intent(context, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
        return PendingIntent.getActivity(context, 0, intent, PendingIntent.FLAG_IMMUTABLE)
    }

    private fun sinceMillis(iso: String): Long? = try {
        if (iso.isEmpty()) null else OffsetDateTime.parse(iso).toInstant().toEpochMilli()
    } catch (_: Exception) {
        null
    }
}
