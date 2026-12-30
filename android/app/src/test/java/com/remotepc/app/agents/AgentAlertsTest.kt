package com.remotepc.app.agents

import com.remotepc.app.data.model.Session
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AgentAlertsTest {
    private fun agent(
        state: String,
        since: String = "2026-12-30T10:00:00-06:00",
        reason: String = "",
        tool: String = "",
        detail: String = "",
        summary: String = "",
        id: String = "s1",
        role: String = "agy",
    ) = Session(
        id = id, name = "Antigravity (brif-fix)", cwd = "", command = "agy", pid = 1, isRunning = true,
        role = role, agentState = state, stateSince = since, stateReason = reason, agentTool = tool,
        stateDetail = detail, agentSummary = summary,
    )

    private fun shell(id: String = "sh") = Session(
        id = id, name = "Shell", cwd = "", command = "pwsh", pid = 2, isRunning = true, role = "shell",
    )

    /** A tracker that has already seen [first] as its baseline. */
    private fun trackerAfter(vararg first: Session) = AgentAlertTracker().also { it.update(first.toList()) }

    private fun kinds(changes: AlertChanges) = changes.post.map { it.kind }

    @Test
    fun firstListingIsOnlyTheBaseline() {
        val changes = AgentAlertTracker().update(listOf(agent("needs_you", reason = "hook_prompt")))
        assertTrue(changes.post.isEmpty())
        assertTrue(changes.clear.isEmpty())
    }

    @Test
    fun firstListingKeepsOnlyTheAlertsThatStillHold() {
        // Alerts from an earlier watch, or from another PC, go unless their terminal still waits on you.
        val changes = AgentAlertTracker().update(
            listOf(
                agent("needs_you", reason = "hook_prompt", id = "s1"),
                agent("working", reason = "hook_tool", id = "s2"),
                agent("waiting", reason = "hook_turn_ended", id = "s3"),
                shell(),
            )
        )
        assertEquals(setOf("s1", "s3"), changes.keepOnly)
        assertEquals(null, AgentAlertTracker().also { it.update(emptyList()) }.update(emptyList()).keepOnly)
    }

    @Test
    fun enteringNeedsYouStuckOrDoneAlerts() {
        for ((state, kind) in listOf(
            "needs_you" to AlertKind.NEEDS_YOU,
            "stuck" to AlertKind.STUCK,
            "done" to AlertKind.DONE,
        )) {
            val tracker = trackerAfter(agent("working", reason = "hook_running"))
            val changes = tracker.update(listOf(agent(state, since = "2026-12-30T10:05:00-06:00")))
            assertEquals(state, listOf(kind), kinds(changes))
            assertEquals(state, listOf("s1"), changes.clear)
        }
    }

    @Test
    fun theSameEventAlertsOnce() {
        val tracker = trackerAfter(agent("working"))
        val prompt = agent("needs_you", since = "2026-12-30T10:05:00-06:00", reason = "hook_prompt")
        assertEquals(1, tracker.update(listOf(prompt)).post.size)
        val again = tracker.update(listOf(prompt))
        assertTrue(again.post.isEmpty())
        assertTrue(again.clear.isEmpty())
    }

    @Test
    fun aNewPromptInTheSameStateAlertsAgain() {
        val tracker = trackerAfter(agent("needs_you", since = "2026-12-30T10:05:00-06:00", reason = "hook_prompt"))
        val changes = tracker.update(listOf(agent("needs_you", since = "2026-12-30T10:09:00-06:00", reason = "hook_prompt")))
        assertEquals(listOf(AlertKind.NEEDS_YOU), kinds(changes))
        assertEquals(listOf("s1"), changes.clear)
    }

    @Test
    fun goingBackToWorkClearsTheAlert() {
        val tracker = trackerAfter(agent("needs_you", reason = "hook_prompt"))
        val changes = tracker.update(listOf(agent("working", since = "2026-12-30T10:06:00-06:00", reason = "hook_tool")))
        assertTrue(changes.post.isEmpty())
        assertEquals(listOf("s1"), changes.clear)
    }

    @Test
    fun aTurnThatEndsAfterWorkAlertsWaiting() {
        val tracker = trackerAfter(agent("working", reason = "hook_running"))
        val changes = tracker.update(listOf(agent("waiting", since = "2026-12-30T10:07:00-06:00", reason = "hook_turn_ended")))
        assertEquals(listOf(AlertKind.WAITING), kinds(changes))
    }

    @Test
    fun aTurnRunningWhenTheWatchStartsAlertsWhenItEnds() {
        val tracker = trackerAfter(agent("working", reason = "hook_tool", tool = "run_command"))
        val changes = tracker.update(listOf(agent("waiting", since = "2026-12-30T10:07:00-06:00", reason = "hook_turn_ended")))
        assertEquals(listOf(AlertKind.WAITING), kinds(changes))
    }

    @Test
    fun claudeStartingOrClearingIsQuiet() {
        // Claude Code's SessionStart (startup, resume, /clear) also leaves it waiting with
        // hook_turn_ended. Its banner counts as output-only work, which is not a turn.
        val starting = trackerAfter(agent("working", reason = "output", role = "claude"))
        val started = starting.update(
            listOf(agent("waiting", since = "2026-12-30T10:00:05-06:00", reason = "hook_turn_ended", role = "claude"))
        )
        assertTrue(started.post.isEmpty())

        val clearing = trackerAfter(agent("waiting", since = "2026-12-30T10:00:00-06:00", reason = "hook_turn_ended", role = "claude"))
        val cleared = clearing.update(
            listOf(agent("waiting", since = "2026-12-30T10:03:00-06:00", reason = "hook_turn_ended", role = "claude"))
        )
        assertTrue(cleared.post.isEmpty())
        assertEquals(listOf("s1"), cleared.clear)
    }

    @Test
    fun eachTurnAlertsOnce() {
        val tracker = trackerAfter(agent("working", reason = "hook_running"))
        assertEquals(1, tracker.update(listOf(agent("waiting", since = "2026-12-30T10:01:00-06:00", reason = "hook_turn_ended"))).post.size)
        // A SessionStart after it (a /clear) is not a second turn end.
        assertTrue(tracker.update(listOf(agent("waiting", since = "2026-12-30T10:02:00-06:00", reason = "hook_turn_ended"))).post.isEmpty())
        tracker.update(listOf(agent("working", since = "2026-12-30T10:03:00-06:00", reason = "hook_running")))
        val second = tracker.update(listOf(agent("waiting", since = "2026-12-30T10:04:00-06:00", reason = "hook_turn_ended")))
        assertEquals(listOf(AlertKind.WAITING), kinds(second))
    }

    @Test
    fun aNewTurnAfterDoneAlertsWhenItEnds() {
        val tracker = trackerAfter(agent("working", reason = "hook_running"))
        assertEquals(listOf(AlertKind.DONE), kinds(tracker.update(listOf(agent("done", since = "2026-12-30T10:01:00-06:00", reason = "report_done")))))
        tracker.update(listOf(agent("working", since = "2026-12-30T10:02:00-06:00", reason = "hook_running")))
        val ended = tracker.update(listOf(agent("waiting", since = "2026-12-30T10:03:00-06:00", reason = "hook_turn_ended")))
        assertEquals(listOf(AlertKind.WAITING), kinds(ended))
    }

    @Test
    fun waitingWithoutAHookTurnEndIsQuiet() {
        // A terminal without hooks waits at every pause in its output.
        val tracker = trackerAfter(agent("working", reason = "output"))
        val changes = tracker.update(listOf(agent("waiting", since = "2026-12-30T10:01:00-06:00", reason = "quiet")))
        assertTrue(changes.post.isEmpty())
        assertEquals(listOf("s1"), changes.clear)
    }

    @Test
    fun waitingAfterYouAnsweredIsQuiet() {
        // The prompt was answered at the PC and the turn ended: you were already there.
        val tracker = trackerAfter(agent("working", reason = "hook_tool"))
        tracker.update(listOf(agent("needs_you", since = "2026-12-30T10:01:00-06:00", reason = "hook_prompt")))
        val changes = tracker.update(listOf(agent("waiting", since = "2026-12-30T10:02:00-06:00", reason = "hook_turn_ended")))
        assertTrue(changes.post.isEmpty())
        assertEquals(listOf("s1"), changes.clear)
    }

    @Test
    fun workAfterYouAnsweredAlertsWhenItEnds() {
        val tracker = trackerAfter(agent("needs_you", reason = "hook_prompt"))
        tracker.update(listOf(agent("working", since = "2026-12-30T10:02:00-06:00", reason = "hook_running")))
        val changes = tracker.update(listOf(agent("waiting", since = "2026-12-30T10:05:00-06:00", reason = "hook_turn_ended")))
        assertEquals(listOf(AlertKind.WAITING), kinds(changes))
    }

    @Test
    fun aNewTerminalAlertsOnlyWhenItNeedsYou() {
        val tracker = trackerAfter()
        val waiting = tracker.update(listOf(agent("waiting", reason = "hook_turn_ended", id = "new1")))
        assertTrue(waiting.post.isEmpty())
        assertTrue(waiting.clear.isEmpty())
        val needs = tracker.update(
            listOf(
                agent("waiting", reason = "hook_turn_ended", id = "new1"),
                agent("needs_you", reason = "hook_prompt", id = "new2"),
            )
        )
        assertEquals(listOf(AlertKind.NEEDS_YOU), kinds(needs))
        assertEquals("new2", needs.post.single().session.id)
    }

    @Test
    fun aClosedTerminalClearsItsAlert() {
        val tracker = trackerAfter(agent("needs_you", reason = "hook_prompt"))
        val changes = tracker.update(emptyList())
        assertTrue(changes.post.isEmpty())
        assertEquals(listOf("s1"), changes.clear)
    }

    @Test
    fun terminalsWithoutAnAgentAreIgnored() {
        val tracker = trackerAfter(shell())
        val changes = tracker.update(listOf(shell(), shell("sh2")))
        assertTrue(changes.post.isEmpty())
        assertTrue(changes.clear.isEmpty())
    }

    @Test
    fun resetMakesTheNextListingTheBaseline() {
        val tracker = trackerAfter(agent("working"))
        tracker.reset()
        assertTrue(tracker.update(listOf(agent("needs_you", since = "2026-12-30T10:05:00-06:00"))).post.isEmpty())
    }

    @Test
    fun titleNamesTheStateAndTheTerminal() {
        val alert = AgentAlert(AlertKind.NEEDS_YOU, agent("needs_you"))
        assertEquals("Needs you · Antigravity (brif-fix)", alertTitle(alert))
    }

    @Test
    fun textSaysWhatTheAgentNeeds() {
        fun text(kind: AlertKind, s: Session) = alertText(AgentAlert(kind, s))
        assertEquals(
            "Asks permission for run_command",
            text(AlertKind.NEEDS_YOU, agent("needs_you", reason = "hook_prompt", tool = "run_command")),
        )
        assertEquals(
            "Asked you a question",
            text(AlertKind.NEEDS_YOU, agent("needs_you", reason = "hook_prompt", tool = "ask_question")),
        )
        assertEquals(
            "Is waiting for your answer",
            text(AlertKind.NEEDS_YOU, agent("needs_you", reason = "hook_prompt")),
        )
        assertEquals(
            "Error: quota exceeded",
            text(AlertKind.NEEDS_YOU, agent("needs_you", reason = "hook_error", detail = "quota exceeded")),
        )
        assertEquals(
            "Asked for your help: which DB schema?",
            text(AlertKind.NEEDS_YOU, agent("needs_you", reason = "report_blocked", summary = "which DB schema?")),
        )
        assertEquals(
            "Task done: PR #42 opened",
            text(AlertKind.DONE, agent("done", reason = "report_done", summary = "PR #42 opened")),
        )
        assertEquals(
            "No progress for 15 min · run_command",
            text(AlertKind.STUCK, agent("stuck", reason = "no_progress", tool = "run_command")),
        )
        assertEquals("Finished its turn", text(AlertKind.WAITING, agent("waiting", reason = "hook_turn_ended")))
        assertEquals("Fixing the login", text(AlertKind.WAITING, agent("waiting", reason = "", summary = "Fixing the login")))
    }

    @Test
    fun watchStatusCountsTheAgentsThatRun() {
        assertEquals("No agents running", watchStatus(listOf(shell())))
        assertEquals("Watching 1 agent", watchStatus(listOf(agent("working"), agent("offline", id = "s2"), shell())))
        assertEquals("Watching 2 agents", watchStatus(listOf(agent("working"), agent("waiting", id = "s2"))))
    }

    @Test
    fun watchStatusSaysWhenOrbitIsTooOldForAlerts() {
        val oldOrbitAgent = agent("", role = "agy")
        assertEquals(
            "This Orbit doesn't report agent states. Update it to get alerts.",
            watchStatus(listOf(oldOrbitAgent, shell())),
        )
        // Every agent closed on a new Orbit: offline states are there, so it does report them.
        assertEquals("No agents running", watchStatus(listOf(agent("offline"))))
    }

    @Test
    fun onlyTerminalAndAgentHintsTriggerAFetch() {
        assertTrue(isAgentHint("""{"type":"sessions"}"""))
        assertTrue(isAgentHint("""{"type":"agents"}"""))
        assertFalse(isAgentHint("""{"type":"bubbles"}"""))
        assertFalse(isAgentHint("not json"))
        assertFalse(isAgentHint("""["sessions"]"""))
    }
}
