package com.remotepc.app.agents

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/** Starts the agent watch again after the phone restarts or the app is updated, if alerts are on. */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        when (intent.action) {
            Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_MY_PACKAGE_REPLACED ->
                AgentWatchService.startIfEnabled(context)
        }
    }
}
