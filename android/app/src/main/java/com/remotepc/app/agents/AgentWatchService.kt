package com.remotepc.app.agents

import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import android.os.IBinder
import android.util.Log
import androidx.core.content.ContextCompat
import com.remotepc.app.data.network.ApiClient
import com.remotepc.app.data.network.AppConfig
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.net.URLEncoder
import java.util.concurrent.TimeUnit
import kotlin.coroutines.coroutineContext

/**
 * Watches the PC's agents while agent alerts are on, and posts a notification when one needs you,
 * gets stuck or finishes.
 *
 * Orbit has no cloud, so there is no push service to wake the phone: this foreground service keeps
 * the Cockpit's /ws/events connection open instead. The daemon sends a small "sessions" hint
 * whenever an agent state changes (also the ones that change with time, such as stuck), and the
 * service then reads the terminal list, where each agent terminal carries its state. A fetch every
 * minute catches a hint lost while reconnecting.
 *
 * It runs as a specialUse foreground service: no other type fits a connection the user keeps open
 * for alerts, and dataSync would stop after 6 hours a day on Android 15.
 */
class AgentWatchService : Service() {
    companion object {
        private const val TAG = "AgentWatch"
        private const val ACTION_RECONNECT = "com.remotepc.app.agents.RECONNECT"
        private const val ACTION_TURN_OFF = "com.remotepc.app.agents.TURN_OFF"

        private const val SAFETY_POLL_MS = 60_000L
        // A burst of hints (a terminal opening, then its agent starting) becomes one fetch.
        private const val DEBOUNCE_MS = 300L
        private const val MIN_BACKOFF_MS = 2_000L
        private const val MAX_BACKOFF_MS = 60_000L

        /** Starts the watch if agent alerts are on: when the app opens, at boot and after an update. */
        fun startIfEnabled(context: Context) {
            if (AppConfig(context).agentAlerts) start(context, null)
        }

        /** After the server's address or token changed: watch the new server. */
        fun reconnect(context: Context) {
            if (AppConfig(context).agentAlerts) start(context, ACTION_RECONNECT)
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, AgentWatchService::class.java))
        }

        /** The "Turn off" action of the ongoing notification. */
        fun turnOffIntent(context: Context): PendingIntent = PendingIntent.getService(
            context, 0,
            Intent(context, AgentWatchService::class.java).setAction(ACTION_TURN_OFF),
            PendingIntent.FLAG_IMMUTABLE,
        )

        private fun start(context: Context, action: String?) {
            val intent = Intent(context, AgentWatchService::class.java).setAction(action)
            try {
                ContextCompat.startForegroundService(context, intent)
            } catch (e: IllegalStateException) {
                // Android refuses a foreground service started from the background; the next app
                // launch starts it again.
                Log.w(TAG, "could not start the agent watch", e)
            }
        }
    }

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val wsClient = OkHttpClient.Builder()
        // Bounds the opening only (a PC that takes the connection but never answers the upgrade):
        // OkHttp lifts the call timeout once a WebSocket is open.
        .callTimeout(15, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .pingInterval(30, TimeUnit.SECONDS)
        .build()

    // Asks for a fetch of the terminal list; conflated, so a burst of hints is one request.
    private val refresh = Channel<Unit>(Channel.CONFLATED)
    // Ends the wait before a reconnect early: the network came back or the server changed.
    private val wake = Channel<Unit>(Channel.CONFLATED)
    // The alert tracker, and which PC it watches (as Settings saved it, while alerts are on): what
    // was asked of another PC is dropped.
    private val alerts = AlertGate(AppConfig.ALERTS_LOCK) {
        if (config.agentAlerts) "${config.baseUrl}#${config.token.hashCode()}" else null
    }

    private lateinit var config: AppConfig
    private lateinit var api: ApiClient
    private lateinit var notifier: AgentNotifier

    @Volatile private var socket: WebSocket? = null
    @Volatile private var status = "Connecting to your PC…"
    private var networkCallback: ConnectivityManager.NetworkCallback? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        config = AppConfig(this)
        api = ApiClient(config)
        notifier = AgentNotifier(this)
        notifier.createChannels()
        scope.launch { refreshLoop() }
        scope.launch { connectionLoop() }
        scope.launch { safetyPoll() }
        watchNetwork()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // Every start must reach startForeground, even one that only turns the watch off.
        goForeground()
        when (intent?.action) {
            ACTION_TURN_OFF -> config.agentAlerts = false
            ACTION_RECONNECT -> {
                alerts.switchServer { notifier.clearAlerts() } // the old PC's alerts open nothing now
                socket?.cancel()
                wake.trySend(Unit)
            }
        }
        if (!config.agentAlerts) {
            alerts.close { notifier.clearAlerts() }
            stopSelf()
            return START_NOT_STICKY
        }
        return START_STICKY
    }

    override fun onDestroy() {
        // A listing on its way posts nothing now. Alerts turned off take their alerts with them;
        // when Android stops the watch instead, it restarts it and they still hold.
        alerts.close { if (!config.agentAlerts) notifier.clearAlerts() }
        networkCallback?.let { getSystemService(ConnectivityManager::class.java)?.unregisterNetworkCallback(it) }
        scope.cancel()
        socket?.cancel()
        super.onDestroy()
    }

    private fun goForeground() {
        val notification = notifier.watchNotification(status)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(
                AgentNotifier.WATCH_NOTIFICATION_ID, notification,
                ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE,
            )
        } else {
            startForeground(AgentNotifier.WATCH_NOTIFICATION_ID, notification)
        }
    }

    private fun setStatus(text: String) {
        if (text == status) return
        status = text
        notifier.updateWatch(text)
    }

    private suspend fun connectionLoop() {
        var backoff = MIN_BACKOFF_MS
        while (coroutineContext.isActive) {
            val ticket = alerts.ticket()
            val opened = CompletableDeferred<Unit>()
            val closed = CompletableDeferred<String>()
            val ws = openEvents(opened, closed)
            socket = ws
            // The PC changed while this connection was opening: it may go to the old one.
            if (!alerts.isCurrent(ticket)) ws?.cancel()
            // Also when the service stops during the wait: onDestroy may have missed this socket.
            val why = try {
                closed.await()
            } finally {
                ws?.cancel()
                socket = null
            }
            if (opened.isCompleted) backoff = MIN_BACKOFF_MS
            setStatus(why)
            withTimeoutOrNull(backoff) { wake.receive() }
            backoff = (backoff * 2).coerceAtMost(MAX_BACKOFF_MS)
        }
    }

    /**
     * Opens /ws/events. [closed] completes when the connection ends or cannot be made, with the
     * line the ongoing notification shows until the next attempt.
     */
    private fun openEvents(opened: CompletableDeferred<Unit>, closed: CompletableDeferred<String>): WebSocket? {
        val url = buildString {
            append("${config.wsUrl}/ws/events")
            if (config.token.isNotEmpty()) append("?token=${URLEncoder.encode(config.token, "UTF-8")}")
        }
        val request = try {
            Request.Builder().url(url).build()
        } catch (e: IllegalArgumentException) {
            Log.w(TAG, "bad server address", e)
            closed.complete("The PC's address in Settings is not valid.")
            return null
        }
        val unreachable = "Can't reach your PC. Retrying…"
        return wsClient.newWebSocket(request, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                opened.complete(Unit)
                refresh.trySend(Unit)
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                if (isAgentHint(text)) refresh.trySend(Unit)
            }

            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                webSocket.close(1000, null)
                closed.complete(unreachable)
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                closed.complete(unreachable)
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                closed.complete(
                    if (response?.code == 401) "Orbit refused the token. Check it in Settings." else unreachable
                )
            }
        })
    }

    /**
     * A listing a minute, in case a hint is lost while reconnecting. Also while /ws/events cannot
     * open: plain HTTP may still reach the PC.
     */
    private suspend fun safetyPoll() {
        while (true) {
            delay(SAFETY_POLL_MS)
            refresh.trySend(Unit)
        }
    }

    private suspend fun refreshLoop() {
        for (signal in refresh) {
            delay(DEBOUNCE_MS)
            refresh.tryReceive() // a hint that came during the wait is covered by this fetch
            val ticket = alerts.ticket()
            val sessions = try {
                api.listSessions()
            } catch (e: Exception) {
                Log.w(TAG, "could not list the terminals", e)
                continue
            }
            // Dropped when the PC changed while this listing was on its way (it may be the old one's),
            // or when the alerts went off.
            if (!alerts.update(ticket, sessions) { notifier.apply(it) }) {
                if (alerts.isWatching) refresh.trySend(Unit)
                continue
            }
            if (socket != null) setStatus(watchStatus(sessions))
        }
    }

    /** Reconnects as soon as the network is back, and over the new one when it changes. */
    private fun watchNetwork() {
        val cm = getSystemService(ConnectivityManager::class.java) ?: return
        val callback = object : ConnectivityManager.NetworkCallback() {
            private var current: Network? = null

            override fun onAvailable(network: Network) {
                val previous = current
                current = network
                if (previous != null && previous != network) socket?.cancel()
                wake.trySend(Unit)
            }

            override fun onLost(network: Network) {
                if (network == current) {
                    current = null
                    socket?.cancel()
                }
            }
        }
        try {
            cm.registerDefaultNetworkCallback(callback)
            networkCallback = callback
        } catch (e: RuntimeException) {
            Log.w(TAG, "could not watch the network", e)
        }
    }
}
