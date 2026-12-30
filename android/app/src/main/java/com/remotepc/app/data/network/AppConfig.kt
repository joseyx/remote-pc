package com.remotepc.app.data.network

import android.content.Context
import android.content.SharedPreferences

class AppConfig(context: Context) {
    private val prefs: SharedPreferences =
        context.getSharedPreferences("remotepc_prefs", Context.MODE_PRIVATE)

    var host: String
        get() = prefs.getString("host", "192.168.1.100") ?: "192.168.1.100"
        set(value) = prefs.edit().putString("host", value.trim()).apply()

    var port: String
        get() = prefs.getString("port", "8080") ?: "8080"
        set(value) = prefs.edit().putString("port", value.trim()).apply()

    var token: String
        get() = prefs.getString("token", "") ?: ""
        set(value) = prefs.edit().putString("token", value.trim()).apply()

    // Agent alerts: a foreground service watches the PC and notifies when an agent needs you.
    var agentAlerts: Boolean
        get() = prefs.getBoolean(KEY_AGENT_ALERTS, false)
        set(value) = prefs.edit().putBoolean(KEY_AGENT_ALERTS, value).apply()

    /**
     * Calls [onChange] on the main thread whenever agentAlerts changes, also from the watch service
     * (its "Turn off" action). Returns the call that stops listening.
     */
    fun watchAgentAlerts(onChange: (Boolean) -> Unit): () -> Unit {
        // SharedPreferences holds its listeners weakly: the returned call keeps this one alive.
        val listener = SharedPreferences.OnSharedPreferenceChangeListener { _, key ->
            if (key == KEY_AGENT_ALERTS) onChange(agentAlerts)
        }
        prefs.registerOnSharedPreferenceChangeListener(listener)
        return { prefs.unregisterOnSharedPreferenceChangeListener(listener) }
    }

    val baseUrl: String
        get() = "http://$host:$port"

    val wsUrl: String
        get() = "ws://$host:$port"

    private companion object {
        const val KEY_AGENT_ALERTS = "agent_alerts"
    }
}
