package com.remotepc.app.agents

import com.remotepc.app.data.model.Session
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

// Agent alerts (Orbit 2.0): what the phone tells you about your agents.
//
// The daemon computes the state of every agent terminal and serves it with the terminal list
// (agentState, stateSince, stateReason, agentTool, agentDialog, stateDetail, agentSummary); see
// docs/orbit-2.0/README.md#agent-state-model. AgentAlertTracker compares each listing with the one
// before and says which terminals deserve a notification and which notifications no longer hold.
// Nothing in this file touches Android, so it is unit tested on the JVM.

/** The states that raise an alert. Each has its own notification channel, so it can be muted. */
enum class AlertKind(val state: String, val label: String) {
    NEEDS_YOU("needs_you", "Needs you"),
    STUCK("stuck", "Stuck"),
    DONE("done", "Done"),
    WAITING("waiting", "Waiting"),
}

data class AgentAlert(val kind: AlertKind, val session: Session)

/**
 * What changed since the last listing: alerts to post, and session IDs whose alert is stale. A
 * session can be in both; remove its old alert first, then post the new one.
 */
data class AlertChanges(
    val post: List<AgentAlert> = emptyList(),
    val clear: List<String> = emptyList(),
    /**
     * Set by the first listing of a watch, as session ID to [alertEvent]. Alerts posted before (by an
     * earlier run of the service, or for another PC) hold only while their terminal is still in the
     * very event they announced: every other alert is stale.
     */
    val keepOnly: Map<String, String>? = null,
)

/** The event an alert announces: a state and since when. The same pair is the same event. */
fun alertEvent(s: Session): String = "${s.agentState}@${s.stateSince}"

class AgentAlertTracker {
    // The last listing's agent terminals by session ID; null until the first listing.
    private var seen: Map<String, Session>? = null

    /** Forgets every terminal, so the next listing only sets the baseline (for another server). */
    fun reset() {
        seen = null
    }

    fun update(sessions: List<Session>): AlertChanges {
        val next = sessions.filter { it.agentState.isNotEmpty() }.associateBy { it.id }
        val prev = seen
        seen = next
        if (prev == null) {
            // The states that were already there when the watch started are not news.
            val keep = next.values.filter { it.agentState in ALERT_STATES }.associate { it.id to alertEvent(it) }
            return AlertChanges(keepOnly = keep)
        }

        val post = mutableListOf<AgentAlert>()
        val clear = mutableListOf<String>()
        for ((id, now) in next) {
            val old = prev[id]
            // The same state since the same time is the same event: it was handled already.
            if (old != null && alertEvent(old) == alertEvent(now)) continue
            if (old != null) clear += id
            alertKind(old, now)?.let { post += AgentAlert(it, now) }
        }
        prev.keys.filterNot { it in next }.forEach { clear += it }
        return AlertChanges(post, clear)
    }
}

/** The alert a terminal deserves on moving from [old] (null for a new terminal) to [now], if any. */
internal fun alertKind(old: Session?, now: Session): AlertKind? = when (now.agentState) {
    AlertKind.NEEDS_YOU.state -> AlertKind.NEEDS_YOU
    AlertKind.STUCK.state -> AlertKind.STUCK
    AlertKind.DONE.state -> AlertKind.DONE
    // A turn that ended without a question, as the CLI's hooks report it. A terminal without hooks
    // counts as waiting at every pause in its output (reason quiet), and a session that started,
    // resumed or cleared waits at a fresh prompt (hook_session_start): neither is a turn that ran.
    // The turn may have run entirely between two listings. Not right after a prompt, though: the
    // turn ended on your answer at the PC, so you are there already.
    AlertKind.WAITING.state ->
        if (now.stateReason == "hook_turn_ended" && old?.agentState != AlertKind.NEEDS_YOU.state) AlertKind.WAITING
        else null
    else -> null
}

private val ALERT_STATES = AlertKind.entries.map { it.state }.toSet()

/**
 * The alert tracker behind [lock], so that a change of PC, or turning the alerts off, cannot slip
 * between checking a listing and posting its alerts: the settings that [watched] reads must be
 * written under the same lock. [watched] names the PC whose alerts to show, as the saved settings
 * say it, or is null while the alerts are off. A listing asked of another PC, or before a
 * [switchServer], is dropped; the first listing of a new PC is a new baseline.
 */
class AlertGate(private val lock: Any = Any(), private val watched: () -> String?) {
    /** The PC a listing or connection was asked of. */
    data class Ticket(val generation: Int, val server: String?)
    private val tracker = AgentAlertTracker()
    private var generation = 0
    private var closed = false
    private var tracked: Ticket? = null

    /** The current PC, to hand back to [update] with the listing asked of it. */
    fun ticket(): Ticket = synchronized(lock) { Ticket(generation, watched()) }

    /** Whether [ticket] still names the PC being watched. */
    fun isCurrent(ticket: Ticket): Boolean = synchronized(lock) { currentLocked(ticket) }

    /** Whether alerts are still on and the gate open: otherwise a dropped listing is not retried. */
    val isWatching: Boolean get() = synchronized(lock) { !closed && watched() != null }

    /**
     * The PC changed: drop what was asked of the old one, and run [clearAlerts] to remove its alerts
     * right away, without waiting for the new PC to answer. Both happen under the lock, so no alert
     * of the old PC can be posted after them.
     */
    fun switchServer(clearAlerts: () -> Unit) {
        synchronized(lock) {
            generation++
            clearAlerts()
        }
    }

    /**
     * The watch stops: no listing reaches the alerts any more. [clearAlerts] runs under the lock, so
     * it waits for alerts being posted and removes them too: with the alerts turned off, nothing
     * would keep them up to date.
     */
    fun close(clearAlerts: () -> Unit = {}) {
        synchronized(lock) {
            closed = true
            clearAlerts()
        }
    }

    /**
     * Feeds a listing asked of the PC at [ticket] to the tracker and hands the changes to [apply],
     * or drops it and returns false when the PC changed since, or the alerts went off. [apply] runs
     * under the lock: a change of PC waits until its alerts are posted, then removes them.
     */
    fun update(ticket: Ticket, sessions: List<Session>, apply: (AlertChanges) -> Unit): Boolean {
        synchronized(lock) {
            if (!currentLocked(ticket)) return false
            if (tracked != ticket) {
                tracker.reset()
                tracked = ticket
            }
            apply(tracker.update(sessions))
            return true
        }
    }

    private fun currentLocked(ticket: Ticket): Boolean =
        !closed && ticket.server != null && ticket == Ticket(generation, watched())
}

/** The notification title: the state, then the terminal, whose name carries its bubble. */
fun alertTitle(alert: AgentAlert): String = "${alert.kind.label} · ${alert.session.name}"

/** The notification text: what the agent is doing, then its own line when it reported one. */
fun alertText(alert: AgentAlert): String {
    val s = alert.session
    val detail = stateDetail(s).replaceFirstChar { it.uppercase() }
    val summary = s.agentSummary.trim()
    return when {
        summary.isEmpty() -> detail
        detail.isEmpty() -> summary
        else -> "$detail: $summary"
    }
}

/** What the agent is doing, in a few words, from the signal behind its state (as the Cockpit says it). */
fun stateDetail(s: Session): String = when (s.stateReason) {
    "hook_tool" -> if (s.agentTool.isNotEmpty()) "using ${s.agentTool}" else "using a tool"
    "hook_prompt" -> when {
        // The daemon tells questions (a question tool, an MCP server asking) from permissions.
        s.agentDialog == "question" -> "asked you a question"
        s.agentTool == "ExitPlanMode" -> "wants you to approve its plan"
        s.agentTool.isEmpty() -> "is waiting for your answer"
        else -> "asks permission for ${s.agentTool}"
    }
    "hook_running" -> "thinking"
    "hook_turn_ended" -> "finished its turn"
    "hook_session_start" -> "ready for a prompt"
    "hook_background" -> "running a background task"
    "hook_error" -> if (s.stateDetail.isNotEmpty()) "error: ${s.stateDetail}" else "ended with an error"
    "report_done" -> "task done"
    "report_blocked" -> "asked for your help"
    "no_progress" -> "no progress for 15 min" + if (s.agentTool.isNotEmpty()) " · ${s.agentTool}" else ""
    "output" -> "writing to the terminal"
    "quiet" -> "terminal is quiet"
    "exited" -> "terminal closed"
    else -> ""
}

/**
 * The line on the ongoing "watching" notification. An Orbit older than 2.0 serves no agent states:
 * say so, or the phone would look like it watches agents it can never alert on.
 */
fun watchStatus(sessions: List<Session>): String {
    val agents = sessions.filter { it.agentState.isNotEmpty() && it.agentState != "offline" }
    if (agents.isEmpty()) {
        val agentTerminals = sessions.any { it.isRunning && (it.role == "claude" || it.role == "agy") }
        return if (agentTerminals && sessions.none { it.agentState.isNotEmpty() }) {
            "This Orbit doesn't report agent states. Update it to get alerts."
        } else {
            "No agents running"
        }
    }
    return if (agents.size == 1) "Watching 1 agent" else "Watching ${agents.size} agents"
}

private val hintJson = Json { ignoreUnknownKeys = true }

/** Whether a /ws/events hint may change an agent state: terminal changes and agent hook events. */
fun isAgentHint(text: String): Boolean = try {
    hintJson.parseToJsonElement(text).jsonObject["type"]?.jsonPrimitive?.content in AGENT_HINTS
} catch (_: Exception) {
    false
}

private val AGENT_HINTS = setOf("sessions", "agents")
