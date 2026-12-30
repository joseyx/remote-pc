package com.remotepc.app.agents

import com.remotepc.app.data.model.Session
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

// Agent alerts (Orbit 2.0): what the phone tells you about your agents.
//
// The daemon computes the state of every agent terminal and serves it with the terminal list
// (agentState, stateSince, stateReason, agentTool, stateDetail, agentSummary); see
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
     * Set by the first listing of a watch: every alert whose session is not in it is stale. Alerts
     * posted before (by an earlier run of the service, or for another PC) hold only while their
     * terminal is still there and in an alert state.
     */
    val keepOnly: Set<String>? = null,
)

class AgentAlertTracker {
    // The last listing's agent terminals by session ID; null until the first listing.
    private var seen: Map<String, Session>? = null
    // Terminals whose current turn the hooks were seen running: only their turn end alerts.
    private val turnRan = mutableSetOf<String>()

    /** Forgets every terminal, so the next listing only sets the baseline (for another server). */
    fun reset() {
        seen = null
        turnRan.clear()
    }

    fun update(sessions: List<Session>): AlertChanges {
        val next = sessions.filter { it.agentState.isNotEmpty() }.associateBy { it.id }
        val prev = seen
        seen = next
        turnRan.retainAll(next.keys)
        if (prev == null) {
            // The states that were already there when the watch started are not news, but a turn
            // that is running now alerts when it ends.
            next.values.filter(::ranTurn).forEach { turnRan += it.id }
            return AlertChanges(keepOnly = next.values.filter { it.agentState in ALERT_STATES }.map { it.id }.toSet())
        }

        val post = mutableListOf<AgentAlert>()
        val clear = mutableListOf<String>()
        for ((id, now) in next) {
            val old = prev[id]
            if (ranTurn(now)) turnRan += id
            // The same state since the same time is the same event: it was handled already.
            if (old != null && old.agentState == now.agentState && old.stateSince == now.stateSince) continue
            if (old != null) clear += id
            val kind = alertKind(now, turnRan = id in turnRan)
            // The turn is over, or you are on it: the next turn end needs a new turn.
            if (now.agentState in TURN_OVER) turnRan -= id
            kind?.let { post += AgentAlert(it, now) }
        }
        prev.keys.filterNot { it in next }.forEach { clear += it }
        return AlertChanges(post, clear)
    }
}

/**
 * The alert a terminal in state [now] deserves, if any. [turnRan]: the hooks were seen running the
 * turn that led here.
 */
internal fun alertKind(now: Session, turnRan: Boolean): AlertKind? = when (now.agentState) {
    AlertKind.NEEDS_YOU.state -> AlertKind.NEEDS_YOU
    AlertKind.STUCK.state -> AlertKind.STUCK
    AlertKind.DONE.state -> AlertKind.DONE
    // A turn that ended without a question. Only when the CLI's hooks saw the turn end, and saw it
    // run first: a terminal without hooks counts as waiting at every pause in its output, and
    // Claude Code's SessionStart (at startup, on resume and on /clear) also leaves its terminal
    // waiting with hook_turn_ended. The daemon sends a hint for every hook event, so the phone
    // sees a turn start; only one that ran entirely while the phone was offline goes unnoticed.
    AlertKind.WAITING.state ->
        if (now.stateReason == "hook_turn_ended" && turnRan) AlertKind.WAITING else null
    else -> null
}

/** Whether the hooks show a turn running: working or stuck on a hook signal, not on terminal output. */
private fun ranTurn(s: Session): Boolean =
    (s.agentState == "working" || s.agentState == "stuck") &&
        (s.stateReason.startsWith("hook_") || s.stateReason == "no_progress")

private val ALERT_STATES = AlertKind.entries.map { it.state }.toSet()
private val TURN_OVER = setOf("needs_you", "done", "waiting", "offline")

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
    "hook_prompt" -> when (s.agentTool) {
        // agy's ask_question and Claude Code's AskUserQuestion are questions, not permissions.
        "ask_question", "AskUserQuestion" -> "asked you a question"
        "ExitPlanMode" -> "wants you to approve its plan"
        "" -> "is waiting for your answer"
        else -> "asks permission for ${s.agentTool}"
    }
    "hook_running" -> "thinking"
    "hook_turn_ended" -> "finished its turn"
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
