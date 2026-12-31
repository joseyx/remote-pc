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
        dialog: String = "",
        detail: String = "",
        summary: String = "",
        id: String = "s1",
        role: String = "agy",
    ) = Session(
        id = id, name = "Antigravity (brif-fix)", cwd = "", command = "agy", pid = 1, isRunning = true,
        role = role, agentState = state, stateSince = since, stateReason = reason, agentTool = tool, agentDialog = dialog,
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
        // Each by the event it announces: an alert about another event of the same terminal is stale.
        val since = "2026-12-30T10:00:00-06:00"
        assertEquals(mapOf("s1" to "needs_you@$since", "s3" to "waiting@$since"), changes.keepOnly)
        assertEquals(null, AgentAlertTracker().also { it.update(emptyList()) }.update(emptyList()).keepOnly)
    }

    @Test
    fun anAlertsEventIsItsStateAndSince() {
        val prompt = agent("needs_you", since = "2026-12-30T10:05:00-06:00", reason = "hook_prompt")
        assertEquals("needs_you@2026-12-30T10:05:00-06:00", alertEvent(prompt))
        // The terminal moved on to Done while no watch ran: the Needs you alert no longer holds.
        assertFalse(alertEvent(prompt) == alertEvent(agent("done", since = "2026-12-30T10:05:00-06:00")))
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
        // Claude Code's SessionStart (startup, resume, /clear) leaves it waiting at a fresh prompt:
        // the daemon says hook_session_start, not hook_turn_ended.
        val starting = trackerAfter(agent("working", reason = "output", role = "claude"))
        val started = starting.update(
            listOf(agent("waiting", since = "2026-12-30T10:00:05-06:00", reason = "hook_session_start", role = "claude"))
        )
        assertTrue(started.post.isEmpty())

        val clearing = trackerAfter(agent("waiting", since = "2026-12-30T10:00:00-06:00", reason = "hook_turn_ended", role = "claude"))
        val cleared = clearing.update(
            listOf(agent("waiting", since = "2026-12-30T10:03:00-06:00", reason = "hook_session_start", role = "claude"))
        )
        assertTrue(cleared.post.isEmpty())
        assertEquals(listOf("s1"), cleared.clear)
    }

    @Test
    fun aWholeTurnBetweenTwoListingsAlertsWaiting() {
        // No listing saw the turn run: after Done, after a /clear and after another turn end.
        for (before in listOf(
            agent("done", reason = "report_done"),
            agent("waiting", reason = "hook_session_start"),
            agent("waiting", reason = "hook_turn_ended"),
        )) {
            val tracker = trackerAfter(before)
            val changes = tracker.update(listOf(agent("waiting", since = "2026-12-30T10:03:00-06:00", reason = "hook_turn_ended")))
            assertEquals(before.stateReason, listOf(AlertKind.WAITING), kinds(changes))
        }
    }

    @Test
    fun eachTurnAlertsOnce() {
        val tracker = trackerAfter(agent("working", reason = "hook_running"))
        assertEquals(1, tracker.update(listOf(agent("waiting", since = "2026-12-30T10:01:00-06:00", reason = "hook_turn_ended"))).post.size)
        assertTrue(tracker.update(listOf(agent("waiting", since = "2026-12-30T10:01:00-06:00", reason = "hook_turn_ended"))).post.isEmpty())
        // A /clear after it is not a second turn end.
        assertTrue(tracker.update(listOf(agent("waiting", since = "2026-12-30T10:02:00-06:00", reason = "hook_session_start"))).post.isEmpty())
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
    fun aNewTerminalAlertsWhenItNeedsYouOrEndedATurn() {
        val tracker = trackerAfter()
        // A new agent waits at its prompt before anyone asked it anything.
        val fresh = tracker.update(
            listOf(
                agent("waiting", reason = "hook_session_start", id = "new1"),
                agent("waiting", reason = "quiet", id = "new2"),
            )
        )
        assertTrue(fresh.post.isEmpty())
        assertTrue(fresh.clear.isEmpty())
        val busy = tracker.update(
            listOf(
                agent("waiting", reason = "hook_session_start", id = "new1"),
                agent("waiting", reason = "quiet", id = "new2"),
                agent("needs_you", reason = "hook_prompt", id = "new3"),
                agent("waiting", reason = "hook_turn_ended", id = "new4"),
            )
        )
        assertEquals(listOf("new3" to AlertKind.NEEDS_YOU, "new4" to AlertKind.WAITING), busy.post.map { it.session.id to it.kind })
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

    // A gate that watches the PC in [server]; null while the alerts are off. Like AppConfig, a
    // write of the setting takes the gate's lock (see settle).
    private class Pc(var server: String? = "pc-a") {
        val lock = Any()
        val gate = AlertGate(lock) { server }
        fun settle(to: String?) = synchronized(lock) { server = to }
        fun feed(vararg sessions: Session): AlertChanges? {
            var changes: AlertChanges? = null
            return if (gate.update(gate.ticket(), sessions.toList()) { changes = it }) changes else null
        }
    }

    private val prompt = agent("needs_you", since = "2026-12-30T10:05:00-06:00", reason = "hook_prompt")

    @Test
    fun aListingAskedOfTheOldPcIsDropped() {
        val pc = Pc()
        pc.feed(agent("working", reason = "hook_running"))
        val ticket = pc.gate.ticket()
        var cleared = false
        pc.gate.switchServer { cleared = true } // the PC changes while the listing is on its way
        assertTrue("the old PC's alerts go at once", cleared)
        assertFalse(pc.gate.isCurrent(ticket))
        val dropped = pc.gate.update(ticket, listOf(prompt)) {
            throw AssertionError("a listing of the old PC must not reach the alerts")
        }
        assertFalse(dropped)
        assertTrue(pc.gate.isWatching)
    }

    @Test
    fun aListingIsDroppedAsSoonAsSettingsSavesAnotherPc() {
        // Settings saves the new PC before the service hears of it.
        val pc = Pc()
        pc.feed(agent("working", reason = "hook_running"))
        val ticket = pc.gate.ticket()
        pc.settle("pc-b")
        assertFalse(pc.gate.update(ticket, listOf(prompt)) { throw AssertionError("the old PC's listing") })
        // The new PC's first listing is a baseline, before the switch and after it.
        val first = pc.feed(prompt.copy(id = "b1"))!!
        assertTrue(first.post.isEmpty())
        assertEquals(setOf("b1"), first.keepOnly!!.keys)
        pc.gate.switchServer {}
        assertTrue(pc.feed(prompt.copy(id = "b1"))!!.keepOnly != null)
    }

    @Test
    fun theNewPcsFirstListingIsABaseline() {
        val pc = Pc()
        pc.feed(agent("working", reason = "hook_running"))
        pc.gate.switchServer {}
        val changes = pc.feed(prompt.copy(id = "b1"))!!
        assertTrue(changes.post.isEmpty())
        // ...which removes the old PC's alerts: their sessions are not in it.
        assertEquals(setOf("b1"), changes.keepOnly!!.keys)
    }

    @Test
    fun aListingOfTheSamePcReachesTheAlerts() {
        val pc = Pc()
        pc.feed(agent("working", reason = "hook_running"))
        assertEquals(listOf(AlertKind.NEEDS_YOU), kinds(pc.feed(prompt)!!))
    }

    @Test
    fun nothingIsPostedOnceTheAlertsAreOff() {
        val off = Pc()
        off.feed(agent("working", reason = "hook_running"))
        val ticket = off.gate.ticket()
        off.settle(null) // the switch in Settings, or the Turn off action
        assertFalse(off.gate.update(ticket, listOf(prompt)) { throw AssertionError("posted after turning off") })
        assertFalse(off.gate.isWatching)

        val stopped = Pc()
        stopped.feed(agent("working", reason = "hook_running"))
        val before = stopped.gate.ticket()
        stopped.gate.close() // the service stops
        assertFalse(stopped.gate.update(before, listOf(prompt)) { throw AssertionError("posted after the watch stopped") })
        assertEquals(null, stopped.feed(prompt))
        assertFalse(stopped.gate.isWatching)
    }

    @Test
    fun turningOffNeverLandsBetweenTheCheckAndThePost() {
        // A listing has passed its check and is posting when the switch in Settings goes off.
        val pc = Pc()
        pc.feed(agent("working", reason = "hook_running"))
        val ticket = pc.gate.ticket()
        val posting = java.util.concurrent.CountDownLatch(1)
        val release = java.util.concurrent.CountDownLatch(1)
        var serverWhenPosted: String? = "unset"
        val poster = Thread {
            pc.gate.update(ticket, listOf(prompt)) {
                posting.countDown()
                release.await()
                serverWhenPosted = pc.server // the post happens while the setting still says on
            }
        }.apply { start() }
        posting.await()
        val writer = Thread { pc.settle(null) }.apply { start() }
        val deadline = System.currentTimeMillis() + 5_000
        while (writer.state != Thread.State.BLOCKED && writer.isAlive && System.currentTimeMillis() < deadline) Thread.yield()
        assertEquals("the write waits for the post", Thread.State.BLOCKED, writer.state)
        release.countDown()
        poster.join(5_000)
        writer.join(5_000)
        assertEquals("pc-a", serverWhenPosted)
        // Once written, no listing gets through: not one asked before, nor a new one.
        assertFalse(pc.gate.update(ticket, listOf(prompt)) { throw AssertionError("posted after turning off") })
        assertEquals(null, pc.feed(prompt))
    }

    @Test
    fun turningOffWaitsForAnAlertBeingPostedAndRemovesIt() {
        // The alerts go off while a listing that passed its check is posting.
        val pc = Pc()
        pc.feed(agent("working", reason = "hook_running"))
        val ticket = pc.gate.ticket()
        val events = java.util.Collections.synchronizedList(mutableListOf<String>())
        val posting = java.util.concurrent.CountDownLatch(1)
        val release = java.util.concurrent.CountDownLatch(1)
        val poster = Thread {
            pc.gate.update(ticket, listOf(prompt)) {
                events += "post"
                posting.countDown()
                release.await()
            }
        }.apply { start() }
        posting.await()
        val closer = Thread { pc.gate.close { events += "clear" } }.apply { start() }
        val deadline = System.currentTimeMillis() + 5_000
        while (closer.state != Thread.State.BLOCKED && closer.isAlive && System.currentTimeMillis() < deadline) Thread.yield()
        assertEquals("turning off waits for the post", Thread.State.BLOCKED, closer.state)
        assertEquals(listOf("post"), events.toList())
        release.countDown()
        poster.join(5_000)
        closer.join(5_000)
        assertEquals(listOf("post", "clear"), events.toList())
        assertFalse(pc.gate.isWatching)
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
            text(AlertKind.NEEDS_YOU, agent("needs_you", reason = "hook_prompt", tool = "run_command", dialog = "permission")),
        )
        assertEquals(
            "Asked you a question",
            text(AlertKind.NEEDS_YOU, agent("needs_you", reason = "hook_prompt", tool = "ask_question", dialog = "question")),
        )
        assertEquals(
            "Asked you a question", // an MCP server asking: no tool
            text(AlertKind.NEEDS_YOU, agent("needs_you", reason = "hook_prompt", dialog = "question")),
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
        assertEquals("ready for a prompt", stateDetail(agent("waiting", reason = "hook_session_start")))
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
